package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const clusterModelSocket = "/run/partyline/responses.sock"

var errClusterLinuxCredentials = errors.New("Linux scheduled Codex jobs need a worker-local OpenAI API key in OPENAI_API_KEY or the Codex file login")

func clusterModelKey(home string) (string, error) {
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		authHome := os.Getenv("CODEX_HOME")
		if authHome == "" {
			authHome = filepath.Join(home, ".codex")
		}
		file := filepath.Join(authHome, "auth.json")
		if clusterServicePath(file) != nil {
			return "", errClusterLinuxCredentials
		}
		f, err := os.Open(file)
		if err != nil {
			return "", errClusterLinuxCredentials
		}
		defer f.Close()
		var auth struct {
			Mode string `json:"auth_mode"`
			Key  string `json:"OPENAI_API_KEY"`
		}
		if json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&auth) != nil || (auth.Mode != "" && auth.Mode != "apikey") {
			return "", errClusterLinuxCredentials
		}
		key = auth.Key
	}
	if key == "" || strings.ContainsAny(key, " \r\n\t") {
		return "", errClusterLinuxCredentials
	}
	return key, nil
}

// Create every upstream request from scratch. Neither an absolute request URI
// nor a caller-supplied header can select where the worker credential goes.
func clusterModelHandler(key string, upstream *url.URL, transport http.RoundTripper) http.Handler {
	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL = new(url.URL)
			*p.Out.URL = *upstream
			p.Out.Host = upstream.Host
			p.Out.Trailer = nil
			p.Out.Header = make(http.Header)
			p.Out.Header.Set("Authorization", "Bearer "+key)
			p.Out.Header.Set("Content-Type", "application/json")
			p.Out.Header.Set("Accept", "text/event-stream")
			if p.In.Header.Get("Content-Encoding") == "zstd" {
				p.Out.Header.Set("Content-Encoding", "zstd")
			}
		},
		ModifyResponse: func(r *http.Response) error {
			if r.StatusCode >= 300 && r.StatusCode < 400 {
				return errors.New("upstream redirect refused")
			}
			contentType := r.Header.Get("Content-Type")
			// Authentication errors can quote all or part of the supplied key.
			if r.StatusCode >= http.StatusBadRequest {
				r.Body.Close()
				const message = "model request refused by upstream"
				r.Body = io.NopCloser(strings.NewReader(message))
				r.ContentLength = int64(len(message))
				contentType = "text/plain"
			}
			r.Header = make(http.Header)
			r.Header.Set("Content-Type", contentType)
			r.Trailer = nil
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "model upstream unavailable", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.RequestURI != "/v1/responses" || len(r.Trailer) != 0 || r.Header.Get("Upgrade") != "" {
			http.NotFound(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
		proxy.ServeHTTP(w, r)
	})
}

func clusterStartModelBroker(key string, deadline time.Time) (string, func(), error) {
	upstream, _ := url.Parse("https://api.openai.com/v1/responses")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	socket, stop, err := clusterServeModelSocket(clusterModelHandler(key, upstream, transport), deadline)
	if err != nil {
		return "", nil, err
	}
	return socket, func() {
		stop()
		transport.CloseIdleConnections()
	}, nil
}

func clusterServeModelSocket(handler http.Handler, deadline time.Time) (string, func(), error) {
	// Run directories may exceed the Unix domain socket path length.
	base := os.TempDir()
	if !filepath.IsAbs(base) || len(filepath.Join(base, "pm-4294967295", "model.sock")) >= 104 {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "pm-")
	if err != nil {
		return "", nil, err
	}
	socket := filepath.Join(dir, "model.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	if err := os.Chmod(socket, 0600); err != nil {
		ln.Close()
		os.RemoveAll(dir)
		return "", nil, err
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	server := &http.Server{Handler: handler, BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	go server.Serve(ln)
	stop := context.AfterFunc(ctx, func() { server.Close() })
	return socket, func() {
		stop()
		cancel()
		server.Close()
		ln.Close()
		os.RemoveAll(dir)
	}, nil
}

// The adapter runs inside the engine container. The mounted socket only serves
// this run, and the worker owns its listener and deadline.
func clusterRunModelAdapter(args []string) error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	job := Spec{Run: "job", Label: "scheduled Codex container", Dir: dir}
	if err := boundaryAllowsLaunch(&job); err != nil {
		return err
	}
	if err := codexJobRefused("codex", dir); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil || self != "/usr/local/bin/ptln" {
		return errors.New("the model adapter requires the scheduled job container")
	}
	fi, err := os.Lstat(clusterModelSocket)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return errors.New("missing job model socket")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", clusterModelSocket)
	}}
	defer transport.CloseIdleConnections()
	target := &url.URL{Scheme: "http", Host: "worker"}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = transport
	proxy.FlushInterval = -1
	srv := &http.Server{Handler: proxy, ReadHeaderTimeout: 10 * time.Second}
	defer srv.Close()
	go srv.Serve(ln)
	if len(args) == 0 || args[0] != "exec" {
		return errors.New("expected a Codex exec command")
	}
	options := []string{"exec", "-c", `model_provider="partyline"`, "-c", `model_providers.partyline.name="Partyline"`, "-c", `model_providers.partyline.wire_api="responses"`, "-c", fmt.Sprintf("model_providers.partyline.base_url=%q", "http://"+ln.Addr().String()+"/v1")}
	cmd := exec.Command("/usr/local/bin/codex", append(options, args[1:]...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
