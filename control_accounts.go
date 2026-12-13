package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"partyline.sh/partyline/internal/cluster"
)

// The web process never reads provider token files. A short-lived native CLI
// handles sign-in. Only its validated challenge crosses the local web API.
type accountRequest struct {
	Provider string `json:"provider"`
	Action   string `json:"action"`
	ID       string `json:"id"`
	Key      string `json:"key"`
}
type accountChallenge struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	URL    string `json:"url,omitempty"`
	Code   string `json:"code,omitempty"`
	Detail string `json:"detail,omitempty"`
}
type accountFlow struct {
	sync.Mutex
	public   accountChallenge
	cancel   context.CancelFunc
	stdin    io.WriteCloser
	owner    string
	provider string
	buffer   string
}

var challengeURL = regexp.MustCompile(`https://[^\s<>"]+`)
var challengeCode = regexp.MustCompile(`\b[A-Z0-9]{4,6}-[A-Z0-9]{4,6}\b`)

func allowedProviderURL(provider, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Scheme != "https" || u.Port() != "" || strings.Contains(raw, "\\") {
		return false
	}
	h := strings.ToLower(u.Hostname())
	switch provider {
	case "claude":
		return h == "claude.ai" || h == "platform.claude.com" || h == "console.anthropic.com"
	case "codex":
		return h == "auth.openai.com" || h == "chatgpt.com"
	}
	return false
}

func (f *accountFlow) Write(b []byte) (int, error) {
	f.Lock()
	defer f.Unlock()
	if f.public.State == "pending" {
		f.buffer += string(b)
		if len(f.buffer) > 8192 {
			f.buffer = f.buffer[len(f.buffer)-8192:]
		}
		out := stripColours(f.buffer)
		for _, link := range challengeURL.FindAllString(out, -1) {
			if allowedProviderURL(f.provider, link) {
				f.public.URL = link
				break
			}
		}
		if f.provider == "codex" {
			f.public.Code = challengeCode.FindString(challengeURL.ReplaceAllString(out, ""))
		}
	}
	return len(b), nil
}
func (f *accountFlow) finish(state, detail string) {
	f.Lock()
	defer f.Unlock()
	if f.public.State != "pending" {
		return
	}
	f.public = accountChallenge{ID: f.public.ID, State: state, Detail: detail}
	f.buffer = ""
	if f.stdin != nil {
		_ = f.stdin.Close()
		f.stdin = nil
	}
	f.cancel()
}
func (f *accountFlow) snapshot() accountChallenge { f.Lock(); defer f.Unlock(); return f.public }

func credentialCmd(ctx context.Context, provider string, args ...string) (*exec.Cmd, error) {
	bin, err := exec.LookPath(provider)
	if err != nil || !filepath.IsAbs(bin) {
		return nil, errors.New("provider CLI unavailable")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = home
	cmd.Env = append(withoutEnv(os.Environ(), []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "BROWSER"}...), "BROWSER=/usr/bin/false", "NO_COLOR=1")
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

func launchAccountFlow(a accountRequest, owner string) (*accountFlow, error) {
	id, err := localPageSecret()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	args := []string{"login", "--device-auth"}
	if a.Provider == "claude" {
		args = []string{"auth", "login"}
	}
	if a.Action == "key" {
		args = []string{"login", "--with-api-key"}
	}
	cmd, err := credentialCmd(ctx, a.Provider, args...)
	if err != nil {
		cancel()
		return nil, err
	}
	f := &accountFlow{public: accountChallenge{ID: id, State: "pending"}, owner: owner, provider: a.Provider, cancel: cancel}
	if a.Action == "key" {
		cmd.Stdin = strings.NewReader(a.Key + "\n")
	} else {
		cmd.Stdout = f
		cmd.Stderr = f
		if a.Provider == "claude" {
			f.stdin, err = cmd.StdinPipe()
			if err != nil {
				cancel()
				return nil, err
			}
		}
	}
	if err = cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	go func() {
		err := cmd.Wait()
		switch {
		case ctx.Err() != nil:
			f.finish("expired", "Sign-in expired. Start again.")
		case err != nil:
			f.finish("failed", "Provider sign-in failed. Check the CLI and account policy.")
		default:
			f.finish("connected", "The provider CLI completed sign-in on this machine.")
		}
	}()
	return f, nil
}

type accountManager struct {
	sync.Mutex
	flows map[string]*accountFlow
}

func (m *accountManager) close() {
	m.Lock()
	defer m.Unlock()
	for _, f := range m.flows {
		f.finish("cancelled", "Cancelled")
	}
	m.flows = nil
}

func freshAccountSession(p *localPage, r *http.Request) string {
	held, _, login := p.cookieHeld(r)
	if !p.machine || !held || time.Since(login) > 15*time.Minute {
		return ""
	}
	session, err := r.Cookie(p.cookieName())
	if err != nil {
		return ""
	}
	return cluster.Fingerprint(session.Value)
}

func (m *accountManager) apply(a accountRequest, owner string) (accountChallenge, int) {
	fail := func(message string, code int) (accountChallenge, int) {
		return accountChallenge{State: "failed", Detail: message}, code
	}
	if owner == "" || (a.Provider != "codex" && a.Provider != "claude" && a.Provider != "jev") {
		return fail("Unknown provider or session", 400)
	}
	m.Lock()
	defer m.Unlock()
	f := m.flows[a.Provider]
	if a.Action == "status" || a.Action == "cancel" || a.Action == "code" {
		if f == nil || !same(f.owner, owner) || !same(f.snapshot().ID, a.ID) {
			return fail("No matching sign-in", 404)
		}
		if a.Action == "cancel" {
			f.finish("cancelled", "Cancelled")
		}
		if a.Action == "code" {
			f.Lock()
			if a.Provider != "claude" || f.stdin == nil || f.public.URL == "" || !panelText(a.Key, 2048) || strings.ContainsAny(a.Key, "\r\n") {
				f.Unlock()
				return fail("No code expected", 400)
			}
			in := f.stdin
			f.stdin = nil
			f.Unlock()
			go func() { defer in.Close(); _, _ = io.WriteString(in, a.Key+"\n") }()
		}
		return f.snapshot(), 200
	}
	if a.Action != "login" && a.Action != "key" || a.Action == "key" && (a.Provider == "claude" || !panelText(a.Key, 4096) || strings.ContainsAny(a.Key, " \t\r\n")) || a.Action == "login" && a.Provider == "jev" {
		return fail("Unsupported sign-in request", 400)
	}
	if a.Provider == "jev" {
		if err := saveJevKey(a.Key); err != nil {
			return fail("Could not save key", 400)
		}
		return accountChallenge{State: "connected", Detail: "Key stored on the selected machine. Service access has not been tested."}, 200
	}
	if f != nil && f.snapshot().State == "pending" {
		return fail("Sign-in already in progress", 409)
	}
	f, err := launchAccountFlow(a, owner)
	if err != nil {
		return fail("Cannot start provider sign-in", 503)
	}
	if m.flows == nil {
		m.flows = map[string]*accountFlow{}
	}
	m.flows[a.Provider] = f
	return f.snapshot(), 200
}

type accountHealth struct {
	Provider string `json:"provider"`
	Method   string `json:"method"`
	State    string `json:"state"`
}

func (m *accountManager) health(ctx context.Context, probe bool) []accountHealth {
	rows := []accountHealth{}
	for _, provider := range []string{"codex", "claude", "jev"} {
		row := accountHealth{provider, "Provider CLI", "Not verified"}
		if provider == "jev" {
			row.Method = "API key"
			row.State = "Key missing"
			if st, err := os.Stat(jevKeyPath()); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
				row.State = "Key stored"
			}
		} else if _, err := exec.LookPath(provider); err != nil {
			row.State = "CLI unavailable"
		} else {
			m.Lock()
			f := m.flows[provider]
			m.Unlock()
			if f != nil {
				row.State = f.snapshot().State
			}
			if probe && row.State != "pending" {
				args := []string{"login", "status"}
				if provider == "claude" {
					args = []string{"auth", "status"}
				}
				check, stop := context.WithTimeout(ctx, 3*time.Second)
				cmd, err := credentialCmd(check, provider, args...)
				row.State = "Sign-in unverified"
				if err == nil && cmd.Run() == nil {
					row.State = "Signed in"
				}
				stop()
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func accountRoutes(p *localPage) {
	manager := new(accountManager)
	p.read("/api/accounts", func(w http.ResponseWriter, r *http.Request) {
		controlJSON(w, map[string]any{"accounts": manager.health(r.Context(), false)})
	})
	p.change("/api/accounts/action", func(w http.ResponseWriter, r *http.Request) {
		owner := freshAccountSession(p, r)
		if owner == "" {
			http.Error(w, "Use a fresh ptln web link in a private window to change account access.", 403)
			return
		}
		var a accountRequest
		if !controlInput(w, r, &a) {
			return
		}
		result, code := manager.apply(a, owner)
		if code != 200 {
			http.Error(w, result.Detail, code)
			return
		}
		controlJSON(w, result)
	})
}
