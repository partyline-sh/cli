// Package api: the CLI's thin client for the partyline control plane.
// Mirrors docs/SYSTEM-DESIGN.md /api/v1 contract. Offline-first: everything
// here is optional sugar — the session engine never requires it.
package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Base is the control plane this invocation talks to, resolved most-explicit first:
//
//  1. PARTYLINE_API   — the caller was explicit about this one command
//  2. ~/.partyline/instance — the instance this machine signed in to (written by login)
//  3. prodBase        — the historical default, which no longer serves an API (see env.go)
//
// Step 2 is the one that was missing. Without it a machine signed in to its own instance still
// sent every un-prefixed command to partyline.sh, so `ptln whoami` said "not logged in" on a box
// that was perfectly logged in, and the daemon and the CLI disagreed about which partyline this
// machine belonged to.
func Base() string {
	if v := strings.TrimSpace(os.Getenv("PARTYLINE_API")); v != "" {
		return strings.TrimRight(v, "/")
	}
	if v := LoadInstance(); v != "" {
		return v
	}
	return strings.TrimRight(prodBase, "/")
}

// Scoped to the control plane this binary is pointed at — see env.go. Production is unchanged
// (~/.partyline/token); staging and local get their own, so dogfooding cannot overwrite a prod
// login.
func tokenPath() string {
	return filepath.Join(ConfigDir(), "token")
}

func LoadToken() string {
	b, err := os.ReadFile(tokenPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

type Client struct {
	Base  string
	Token string
	HTTP  *http.Client
}

func New() *Client {
	return &Client{Base: Base(), Token: LoadToken(), HTTP: HTTPClient(15 * time.Second)}
}

func (c *Client) do(method, path string, in, out any) error {
	body := bytes.NewReader(nil)
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.Base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(res.Body).Decode(&e)
		if e.Error == "" {
			e.Error = res.Status
		}
		return fmt.Errorf("%s", e.Error)
	}
	if out != nil {
		return json.NewDecoder(res.Body).Decode(out)
	}
	return nil
}

// ----- Common Ground: threads + context blocks -----

type Thread struct {
	ID string `json:"id"`
	// ProjectLabel is the project this thread's work belongs to, resolved server-side. It is the
	// machine-independent answer to "which project does this run in?" — the question that used to be
	// answered only by the session's working directory, which is wrong whenever a session is bound to
	// a thread for a repo it is not sitting in.
	ProjectLabel string `json:"-"`
	OrgID        string `json:"org_id"`
	Title        string `json:"title"`
	Visibility   string `json:"visibility"` // "private" | "team"
	CreatedBy    string `json:"created_by"`
	CreatedAt    string `json:"created_at"`
}

type ContextBlock struct {
	ID        int64    `json:"id"`
	Kind      string   `json:"kind"`
	Body      string   `json:"body"`
	Author    string   `json:"author"`
	Engine    string   `json:"engine"`
	Status    string   `json:"status"`
	Entities  []string `json:"entities,omitempty"` // slugs of what the fact is about (E7.1)
	CreatedAt string   `json:"created_at"`
}

// GetThread returns one thread + its current block feed (RLS-gated).
func (c *Client) GetThread(id string) (*Thread, []ContextBlock, error) {
	var r struct {
		Thread       Thread         `json:"thread"`
		ProjectLabel string         `json:"project_label"`
		Blocks       []ContextBlock `json:"blocks"`
	}
	if err := c.do("GET", "/api/v1/threads/"+id, nil, &r); err != nil {
		return nil, nil, err
	}
	r.Thread.ProjectLabel = r.ProjectLabel
	return &r.Thread, r.Blocks, nil
}

// SendTelemetry posts the anonymous "active install" ping (Telemetry C): a random client
// install-id + version + os, nothing else. No auth (it's identity-free by design). Best-effort — a
// failure is ignored by the caller; the CLI gates this on the user's telemetry opt-out.
func (c *Client) SendTelemetry(installID, cliVersion, goos string) error {
	body, _ := json.Marshal(map[string]string{"install_id": installID, "version": cliVersion, "os": goos})
	req, err := http.NewRequest("POST", c.Base+"/api/v1/telemetry", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := HTTPClient(4 * time.Second).Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}
