package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"partyline.sh/partyline/internal/cluster"
)

// Only the local, authenticated machine page may enqueue a request. The
// separate coordinator service holds one in-flight exchange per worker in RAM.
type accountBox struct {
	Public []byte `json:"public,omitempty"`
	Nonce  []byte `json:"nonce"`
	Data   []byte `json:"data"`
}
type accountMessage struct {
	ID    string     `json:"id"`
	Owner string     `json:"owner,omitempty"`
	Box   accountBox `json:"box"`
}
type accountPoll struct {
	Public []byte          `json:"public"`
	Reply  *accountMessage `json:"reply,omitempty"`
}
type accountWebCall struct {
	Worker string      `json:"worker"`
	Owner  string      `json:"owner,omitempty"`
	Box    *accountBox `json:"box,omitempty"`
}
type accountExchange struct {
	command accountMessage
	reply   chan accountBox
	sent    bool
}
type accountPeer struct {
	public   []byte
	seen     time.Time
	wake     chan struct{}
	exchange *accountExchange
}
type clusterAccountRelay struct {
	sync.Mutex
	peers     map[string]*accountPeer
	db        *cluster.Store
	server    *http.Server
	socketDir string
}

func (n clusterNode) startAccountRelay(ctx context.Context, db *cluster.Store) (*clusterAccountRelay, error) {
	// macOS has a 104-byte sockaddr_un path, including for long home paths.
	base := ""
	if runtime.GOOS == "darwin" {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "ptln-acct-")
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(dir, "rpc")
	if !filepath.IsAbs(socket) || len(socket) >= 104 {
		os.Remove(dir)
		return nil, errors.New("set TMPDIR to a shorter absolute directory for the coordinator account socket")
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Remove(dir)
		return nil, err
	}
	relay := &clusterAccountRelay{peers: map[string]*accountPeer{}, db: db, socketDir: dir}
	relay.server = &http.Server{Handler: http.HandlerFunc(relay.local), BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 20 * time.Second, MaxHeaderBytes: 2048}
	if err = writeJobsJSON(filepath.Join(n.dir, "account-relay.json"), socket); err != nil {
		ln.Close()
		os.Remove(dir)
		return nil, err
	}
	go relay.server.Serve(ln)
	return relay, nil
}
func (q *clusterAccountRelay) Close() {
	_ = q.server.Close()
	_ = os.Remove(q.socketDir)
}
func validAccountBox(b accountBox) bool {
	return len(b.Nonce) == 12 && len(b.Data) >= 16 && len(b.Data) <= 16384
}
func (q *clusterAccountRelay) poll(w http.ResponseWriter, r *http.Request, worker string) {
	var p accountPoll
	if !clusterDecode(w, r, &p) {
		return
	}
	if _, err := ecdh.P256().NewPublicKey(p.Public); err != nil || p.Reply != nil && !validAccountBox(p.Reply.Box) {
		http.Error(w, "Invalid account exchange", 400)
		return
	}
	now := time.Now()
	q.Lock()
	for id, peer := range q.peers {
		if peer.exchange == nil && now.Sub(peer.seen) > 30*time.Second {
			delete(q.peers, id)
		}
	}
	peer := q.peers[worker]
	if peer == nil || !bytes.Equal(peer.public, p.Public) {
		peer = &accountPeer{public: p.Public, wake: make(chan struct{}, 1)}
		q.peers[worker] = peer
	}
	peer.seen = now
	if ex := peer.exchange; ex != nil && p.Reply != nil && ex.sent && same(ex.command.ID, p.Reply.ID) {
		select {
		case ex.reply <- p.Reply.Box:
		default:
		}
	}
	q.Unlock()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		q.Lock()
		ex := peer.exchange
		if ex != nil && !ex.sent && q.peers[worker] == peer {
			ex.sent = true
			command := ex.command
			q.Unlock()
			if !q.db.Authorized(worker) {
				http.Error(w, "Worker unavailable", 403)
				return
			}
			clusterJSON(w, command)
			return
		}
		q.Unlock()
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			clusterJSON(w, accountMessage{})
			return
		case <-peer.wake:
		}
	}
}

func (q *clusterAccountRelay) local(w http.ResponseWriter, r *http.Request) {
	var a accountWebCall
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", 405)
		return
	}
	if !clusterDecode(w, r, &a) {
		return
	}
	if !q.db.Authorized(a.Worker) {
		http.Error(w, "Worker unavailable", 403)
		return
	}
	q.Lock()
	peer := q.peers[a.Worker]
	if peer == nil || time.Since(peer.seen) > 12*time.Second {
		q.Unlock()
		http.Error(w, "Worker offline or remote account access disabled on worker", 409)
		return
	}
	if a.Box == nil {
		public := peer.public
		q.Unlock()
		clusterJSON(w, accountPoll{Public: public})
		return
	}
	if len(a.Owner) != 64 || !validAccountBox(*a.Box) || len(a.Box.Public) != 65 {
		q.Unlock()
		http.Error(w, "Invalid account request", 400)
		return
	}
	if peer.exchange != nil {
		q.Unlock()
		http.Error(w, "Worker is handling another account request", 409)
		return
	}
	id, err := cluster.Secret()
	if err != nil {
		q.Unlock()
		http.Error(w, "Account request unavailable", 503)
		return
	}
	ex := &accountExchange{command: accountMessage{ID: id, Owner: a.Owner, Box: *a.Box}, reply: make(chan accountBox, 1)}
	peer.exchange = ex
	select {
	case peer.wake <- struct{}{}:
	default:
	}
	q.Unlock()
	defer func() { q.Lock(); peer.exchange = nil; q.Unlock() }()
	select {
	case <-r.Context().Done():
	case <-time.After(14 * time.Second):
		http.Error(w, "Worker account request timed out. Check account status before retrying.", 504)
	case reply := <-ex.reply:
		if !q.db.Authorized(a.Worker) {
			http.Error(w, "Worker unavailable", 403)
			return
		}
		clusterJSON(w, reply)
	}
}

func clusterAccountRoutes(page *localPage) {
	page.change("/api/machines/accounts", func(w http.ResponseWriter, r *http.Request) {
		owner := freshAccountSession(page, r)
		if owner == "" {
			http.Error(w, "Open a fresh ptln web link in a private window to manage worker accounts.", 403)
			return
		}
		var input struct {
			Worker string      `json:"worker"`
			Box    *accountBox `json:"box,omitempty"`
		}
		if !controlInput(w, r, &input) {
			return
		}
		n, err := localCluster()
		var path string
		if err != nil || readJobsJSON(filepath.Join(n.dir, "account-relay.json"), &path) != nil || path == "" {
			http.Error(w, "Start the coordinator service to manage worker accounts.", 503)
			return
		}
		payload, _ := json.Marshal(accountWebCall{input.Worker, owner, input.Box})
		transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		}}
		defer transport.CloseIdleConnections()
		req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, "http://localhost/accounts", bytes.NewReader(payload))
		res, err := (&http.Client{Transport: transport, Timeout: 16 * time.Second}).Do(req)
		if err != nil {
			http.Error(w, "Worker account service unavailable", 503)
			return
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			// Only fixed relay errors reach the page.
			switch res.StatusCode {
			case 409:
				http.Error(w, "Worker unavailable or busy. Enable account management on the worker and try again.", 409)
			case 504:
				http.Error(w, "Worker timed out. Check account status before retrying.", 504)
			default:
				http.Error(w, "Worker account request refused", res.StatusCode)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.Copy(w, io.LimitReader(res.Body, 32<<10))
	})
	page.read("/api/machines/account-access", func(w http.ResponseWriter, r *http.Request) {
		n, err := localCluster()
		c, e := n.worker()
		clusterJSON(w, map[string]bool{"enabled": err == nil && e == nil && n.accountsAllowed(c)})
	})
	page.change("/api/machines/account-consent", func(w http.ResponseWriter, r *http.Request) {
		if freshAccountSession(page, r) == "" {
			http.Error(w, "Open a fresh ptln web link to change worker consent.", 403)
			return
		}
		var in struct {
			Action string `json:"action"`
		}
		if !controlInput(w, r, &in) {
			return
		}
		n, err := localCluster()
		if err == nil {
			err = n.accountConsentCLI([]string{in.Action}, io.Discard)
		}
		if err != nil {
			http.Error(w, "Worker enrollment and allow or deny are required.", 409)
			return
		}
		clusterJSON(w, struct{}{})
	})
}
func (n clusterNode) accountConsentCLI(args []string, out io.Writer) error {
	c, err := n.worker()
	if err != nil {
		return err
	}
	if len(args) != 1 || (args[0] != "allow" && args[0] != "deny") {
		return errors.New("use ptln cluster accounts allow|deny on the enrolled worker")
	}
	binding := ""
	if args[0] == "allow" {
		binding = accountConsentBinding(c)
	}
	if err = writeJobsJSON(filepath.Join(n.dir, "account-consent.json"), binding); err != nil {
		return err
	}
	_, err = io.WriteString(out, "Worker account management: "+args[0]+"\n")
	return err
}
func accountConsentBinding(c clusterConfig) string {
	return cluster.Fingerprint(c.Token + "\n" + c.URL)
}
func (n clusterNode) accountsAllowed(c clusterConfig) bool {
	var binding string
	return readJobsJSON(filepath.Join(n.dir, "account-consent.json"), &binding) == nil && same(binding, accountConsentBinding(c))
}
