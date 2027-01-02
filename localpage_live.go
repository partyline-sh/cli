package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// One page server per person. A running server records its pid and port in page.json, so a
// later `ptln web` (the ctrl-\ menu's "web page" entry runs one each time) finds it instead of
// starting another. The sign-in link it then opens needs a one-time token the running server will
// take: the command mints one and leaves its SHA-256 as a file name in page-tokens/, and the
// server accepts a token whose hash is there, once, deleting the file as it does. Only the same OS
// user can write in that directory, which is the trust the page already has (localpage.go); the
// directory holds hashes, never a token.

// localPageTokenLife is how long a minted sign-in link may wait to be opened.
const localPageTokenLife = 3 * time.Minute

type localPageRecord struct {
	PID  int    `json:"pid"`
	Port string `json:"port"`
	// Secret proves a listener on Port is the server that wrote this record: only it, and whoever
	// can read this private file, can answer a nonce with its HMAC under the secret.
	Secret string `json:"secret"`
	By     string `json:"by,omitempty"` // who serves it: the watcher, or a command in the foreground
}

// localPageProbe is the route a later `ptln web` asks, before it mints a token or opens
// anything: GET with a nonce, answered with the nonce's HMAC-SHA256 under the record's secret.
const localPageProbe = "/api/alive"

func localPageProof(secret, nonce string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(nonce))
	return hex.EncodeToString(mac.Sum(nil))
}

func localPageRecordPath() string { return filepath.Join(usageDir(), "page.json") }
func localPageTokensDir() string  { return filepath.Join(usageDir(), "page-tokens") }

// record writes this server's pid, port and a new secret; the function it returns removes the
// record on exit, unless another server has replaced it by then.
func (p *localPage) record() (func(), error) {
	if err := os.MkdirAll(usageDir(), 0o700); err != nil {
		return nil, err
	}
	secret, err := localPageSecret()
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.secret = secret
	p.mu.Unlock()
	mine := localPageRecord{PID: os.Getpid(), Port: p.port, Secret: secret, By: p.by}
	b, _ := json.Marshal(mine)
	path := localPageRecordPath()
	// A temporary file of its own name (created 0600): two servers starting at once do not write
	// through each other's.
	tmp, err := os.CreateTemp(usageDir(), "page-*.json.tmp")
	if err != nil {
		return nil, err
	}
	_, err = tmp.Write(append(b, '\n'))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	return func() {
		if now, ok := readLocalPageRecord(); ok && now == mine {
			_ = os.Remove(path)
		}
	}, nil
}

// readLocalPageRecord reads the record. Its port is a number in range, kept as that number's own
// digits: an address is built from 127.0.0.1 and it, and from nothing else the file says.
func readLocalPageRecord() (localPageRecord, bool) {
	var r localPageRecord
	b, err := os.ReadFile(localPageRecordPath())
	if err != nil || json.Unmarshal(b, &r) != nil || r.PID <= 0 || r.Secret == "" {
		return r, false
	}
	port, err := strconv.Atoi(r.Port)
	if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != r.Port {
		return r, false
	}
	return r, true
}

// liveLocalPage is the port of a page server that is running now and is the one that wrote the
// record: its process exists, and the listener on its port answers a fresh nonce with the HMAC
// only the record's secret gives. Anything else is stale (the process is gone, nothing answers,
// or the port now belongs to some other listener): it is ignored, gets no token and no browser,
// and the next server replaces the record.
func liveLocalPage() (string, bool) {
	r, ok := readLocalPageRecord()
	if !ok {
		return "", false
	}
	if err := syscall.Kill(r.PID, 0); err != nil && err != syscall.EPERM {
		return "", false
	}
	nonce, err := localPageSecret()
	if err != nil {
		return "", false
	}
	// Asked without a cookie, and not counted as use.
	client := http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get("http://127.0.0.1:" + r.Port + localPageProbe + "?nonce=" + nonce)
	if err != nil {
		return "", false
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 256))
	if res.StatusCode != http.StatusOK || !same(strings.TrimSpace(string(answer)), localPageProof(r.Secret, nonce)) {
		return "", false
	}
	return r.Port, true
}

func localPageTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// What a minted token's file holds: whether the sign-in it makes may decide what waits for the
// person (loop_web_decide.go). An agent can run `ptln web --print` and open the link itself, so a
// link minted below an engine (engineAncestor, the check gateAllowed makes for the popup) signs a
// browser in to view only. A file without either word, from an older ptln, is view only too.
const (
	localPageTokenDecide = "decide"
	localPageTokenView   = "view"
)

// mintLocalPageToken makes a one-time token for a running server and leaves its hash for it,
// holding whether the minting process runs below an engine.
func mintLocalPageToken() (string, error) {
	token, err := localPageSecret()
	if err != nil {
		return "", err
	}
	dir := localPageTokensDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	dropOldLocalPageTokens(dir)
	f, err := os.OpenFile(filepath.Join(dir, localPageTokenHash(token)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	kind := localPageTokenDecide
	if pid, _ := engineAncestor(); pid > 0 {
		kind = localPageTokenView
	}
	_, err = f.WriteString(kind + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return token, err
}

// takeLocalPageToken accepts a minted token once: the file named by its hash is removed, and the
// token counts only when this call removed it and it was not older than localPageTokenLife. decide
// is what the file holds: a sign-in that may decide.
func takeLocalPageToken(token string) (ok, decide bool) {
	if token == "" {
		return false, false
	}
	path := filepath.Join(localPageTokensDir(), localPageTokenHash(token))
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false, false
	}
	b, _ := os.ReadFile(path)
	if os.Remove(path) != nil || !localPageTokenFresh(info.ModTime()) {
		return false, false
	}
	return true, strings.TrimSpace(string(b)) == localPageTokenDecide
}

// localPageTokenFresh: written within the token's life, and not in the future. A file dated ahead
// would otherwise stay good for as long as its date says.
func localPageTokenFresh(written time.Time) bool {
	age := time.Since(written)
	return age <= localPageTokenLife && age >= -2*time.Second // a clock's grain, not a date ahead
}

// dropOldLocalPageTokens removes hashes nobody opened in time, and any dated in the future.
func dropOldLocalPageTokens(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !localPageTokenFresh(info.ModTime()) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
