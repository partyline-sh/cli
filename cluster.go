package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
	"partyline.sh/partyline/internal/clispec"
	"partyline.sh/partyline/internal/cluster"
)

type clusterConfig struct {
	Name  string
	URL   string
	Token string
}
type clusterNode struct {
	dir, home  string
	runner     *localJobsRunner
	linuxProbe *clusterLinuxProbe
}

func localCluster() (clusterNode, error) {
	home, err := os.UserHomeDir()
	return clusterNode{dir: filepath.Join(home, ".partyline", "cluster"), home: home}, err
}
func (n clusterNode) role() (string, error) {
	for _, v := range []struct{ file, role string }{{"coordinator.json", "coordinator"}, {"worker.json", "worker"}} {
		_, err := os.Stat(filepath.Join(n.dir, v.file))
		if err == nil {
			return v.role, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return "standalone", nil
}
func (n clusterNode) database() (*cluster.Store, error) {
	role, err := n.role()
	if err != nil {
		return nil, err
	}
	if role != "coordinator" {
		return nil, errors.New("initialize this coordinator with ptln cluster init")
	}
	return cluster.OpenExisting(n.dir)
}
func (n clusterNode) worker() (clusterConfig, error) {
	var c clusterConfig
	err := readJobsJSON(filepath.Join(n.dir, "worker.json"), &c)
	if err == nil && c.Token == "" {
		err = errors.New("pair this worker first")
	}
	return c, err
}
func clusterMain(args []string) {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	n, err := localCluster()
	if err == nil {
		err = n.cli(ctx, args, os.Stdin, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, jobsText(err.Error()))
		os.Exit(1)
	}
}

func (n clusterNode) cli(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" || args[0] == "-h" {
		s, _ := clispec.Lookup("cluster")
		clispec.PrintHelp(out, s)
		return nil
	}
	switch args[0] {
	case "init":
		if len(args) != 1 {
			break
		}
		return withJobsFileLock(filepath.Join(n.dir, "config.lock"), func() error {
			role, err := n.role()
			if err != nil {
				return err
			}
			if role == "worker" {
				return errors.New("this host is paired to a coordinator")
			}
			if role == "coordinator" {
				db, e := cluster.OpenExisting(n.dir)
				if e != nil {
					return e
				}
				return db.Close()
			}
			db, err := cluster.Open(n.dir)
			if err != nil {
				return err
			}
			defer db.Close()
			return writeJobsJSON(filepath.Join(n.dir, "coordinator.json"), struct{}{})
		})
	case "serve":
		if len(args) > 2 {
			break
		}
		addr := "127.0.0.1:7794"
		if len(args) == 2 {
			addr = args[1]
		}
		host, _, err := net.SplitHostPort(addr)
		if err != nil || !net.ParseIP(host).IsLoopback() {
			return errors.New("listen address must be a numeric loopback address and port")
		}
		db, err := n.database()
		if err != nil {
			return err
		}
		defer db.Close()
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return err
		}
		accountRelay, err := n.startAccountRelay(ctx, db)
		if err != nil {
			ln.Close()
			return err
		}
		defer accountRelay.Close()
		srv := &http.Server{Handler: n.protocol(db, accountRelay), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 8192}
		done := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				_ = srv.Close()
			case <-done:
			}
		}()
		tickCtx, stop := context.WithCancel(ctx)
		defer stop()
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			localDone := make(chan struct{})
			go func() { defer close(localDone); n.localScheduleLoop(tickCtx) }()
			n.scheduleLoop(tickCtx, db)
			<-localDone
		}()
		fmt.Fprintln(out, ln.Addr())
		err = srv.Serve(ln)
		close(done)
		stop()
		<-finished
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case "invite":
		if len(args) != 1 {
			break
		}
		db, err := n.database()
		if err != nil {
			return err
		}
		defer db.Close()
		v, err := db.Invite(time.Now())
		if err == nil {
			fmt.Fprintln(out, v.Invitation)
		}
		return err
	case "pair":
		if len(args) != 3 {
			break
		}
		server, err := clusterURL(args[1])
		if err != nil {
			return err
		}
		if !cluster.Label.MatchString(args[2]) {
			return errors.New("invalid machine name")
		}
		return withJobsFileLock(filepath.Join(n.dir, "config.lock"), func() error {
			role, err := n.role()
			if err != nil {
				return err
			}
			if role == "coordinator" {
				return errors.New("this host owns the coordinator; pair a separate worker installation")
			}
			if role == "worker" {
				c, err := n.worker()
				if err != nil {
					return err
				}
				if c.Name != args[2] || c.URL != server {
					return errors.New("worker already paired to another coordinator or name")
				}
				fmt.Fprintln(out, "Worker fingerprint", cluster.Fingerprint(c.Token))
				return nil
			}
			fmt.Fprintln(out, "Enter the one-time invitation")
			var key string
			if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
				v, e := term.ReadPassword(int(f.Fd()))
				if e != nil {
					return e
				}
				key = string(v)
				fmt.Fprintln(out)
			} else {
				v, e := bufio.NewReader(io.LimitReader(in, 256)).ReadString('\n')
				if e != nil && !errors.Is(e, io.EOF) {
					return e
				}
				key = strings.TrimSpace(v)
			}
			pending := filepath.Join(n.dir, "pairing.json")
			var c clusterConfig
			if err = readJobsJSON(pending, &c); err != nil {
				return err
			}
			if c.Token == "" || c.URL != server || c.Name != args[2] {
				c.Token, err = cluster.Secret()
				if err != nil {
					return err
				}
				c.URL = server
				c.Name = args[2]
				if err = writeJobsJSON(pending, c); err != nil {
					return err
				}
			}
			if err = clusterCall(ctx, c, "/enroll", map[string]string{"name": c.Name, "invitation": key}, nil); err != nil {
				if errors.Is(err, cluster.ErrDenied) {
					_ = os.Remove(pending)
				}
				return err
			}
			if err = os.Rename(pending, filepath.Join(n.dir, "worker.json")); err != nil {
				return err
			}
			fmt.Fprintln(out, "Worker fingerprint", cluster.Fingerprint(c.Token))
			return nil
		})
	case "loop":
		return n.loopCLI(args[1:], out)
	case "local-schedules":
		return n.localSchedulesCLI(args[1:], out)
	case "linux-image":
		if len(args) != 2 {
			break
		}
		if !clusterImageDigest.MatchString(args[1]) {
			return errors.New("use an image pinned by repository@sha256:digest")
		}
		return writeJobsJSON(filepath.Join(n.dir, "linux-image.json"), args[1])
	case "restore-receipt":
		if len(args) != 3 {
			break
		}
		var j clusterJournal
		dec := json.NewDecoder(io.LimitReader(in, 1<<20))
		dec.DisallowUnknownFields()
		if dec.Decode(&j) != nil || dec.Decode(new(any)) != io.EOF || j.Receipt == nil || j.Task.ID != args[1] || j.Task.Worker != args[2] {
			return errors.New("supply the matching worker assignment with a completed receipt on stdin")
		}
		db, err := n.database()
		if err != nil {
			return err
		}
		defer db.Close()
		return db.RestoreReceipt(j.Task, j.Receipt.Result, j.Receipt.Usage)
	case "reconcile":
		if len(args) != 3 {
			break
		}
		return n.reconcile(args[1], args[2])
	case "sync-usage":
		if len(args) != 1 {
			break
		}
		c, err := n.worker()
		if err != nil {
			return err
		}
		return n.syncUsage(ctx, c)
	case "accounts":
		return n.accountConsentCLI(args[1:], out)
	case "worker":
		if len(args) > 2 || (len(args) == 2 && args[1] != "--share-usage") {
			break
		}
		c, err := n.worker()
		if err != nil {
			return err
		}
		if len(args) == 2 {
			shareCtx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() { defer close(done); n.shareUsage(shareCtx, c) }()
			defer func() { cancel(); <-done }()
		}
		n.linuxProbe = &clusterLinuxProbe{}
		return n.workerLoop(ctx, c)
	case "approve", "pause", "resume", "drain", "remove":
		if len(args) != 2 {
			break
		}
		db, err := n.database()
		if err != nil {
			return err
		}
		defer db.Close()
		return db.Action(args[1], args[0], args[1])
	case "status":
		if len(args) != 1 {
			break
		}
		v, err := n.inventory()
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(v)
	}
	return errors.New("see ptln cluster --help for command arguments")
}

// The default transport's environment proxy and redirect behavior must never
// forward a worker credential outside its configured private endpoint.
func clusterURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" || u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
		return "", errors.New("use an HTTPS origin or a numeric loopback HTTP origin through a private tunnel")
	}
	return u.Scheme + "://" + u.Host, nil
}
