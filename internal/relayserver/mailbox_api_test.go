package relayserver

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

var mailboxPhone = strings.Repeat("33", 16)
var mailboxDevice = strings.Repeat("44", 32)

// Recorder requests use TLS metadata without opening sockets or contacting hosts.
func mailboxFixture(t *testing.T) *Server {
	t.Helper()
	s, err := Open(Config{Database: filepath.Join(t.TempDir(), "private", "relay.sqlite"), Origin: "https://relay.test", InitialID: fixtureID, InitialHash: Digest(fixtureToken)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err = s.db.Exec("INSERT INTO devices VALUES(?,?,?)", fixtureID, mailboxPhone, Digest(mailboxDevice)); err != nil {
		t.Fatal(err)
	}
	other := strings.Repeat("66", 16)
	if _, err = s.db.Exec("INSERT INTO devices VALUES(?,?,?),(?,?,?)", fixtureID, other, Digest(fixtureToken), other, mailboxPhone, Digest(fixtureToken)); err != nil {
		t.Fatal(err)
	}
	return s
}

func mailboxPost(s *Server, path string, body map[string]any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "https://relay.test"+path, strings.NewReader(string(raw)))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestMailboxSharedAPI(t *testing.T) {
	var cases []struct {
		Name  string
		Steps []struct {
			Path, Method, Scheme string
			Body                 map[string]any
			Status               int
			JSON                 any
			Headers              map[string]string
			Padding, LargeHeader int
		}
	}
	raw, err := os.ReadFile("../mailbox/testdata/api.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"$machine": fixtureID, "$phone": mailboxPhone, "$token": fixtureToken, "$device": mailboxDevice, "$locked": strings.Repeat("55", 32), "$other": strings.Repeat("66", 16)}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			s := mailboxFixture(t)
			for i, step := range c.Steps {
				body := map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": fixtureToken}
				for key, value := range step.Body {
					if v, ok := value.(string); ok {
						if replacement, exists := values[v]; exists {
							value = replacement
						}
					}
					body[key] = value
				}
				raw, _ := json.Marshal(body)
				if step.Padding > 0 {
					raw = []byte(strings.Repeat("x", step.Padding))
				}
				method, scheme := step.Method, step.Scheme
				if method == "" {
					method = "POST"
				}
				if scheme == "" {
					scheme = "https"
				}
				r := httptest.NewRequest(method, scheme+"://relay.test"+step.Path, strings.NewReader(string(raw)))
				if step.Padding > 0 {
					r.ContentLength = -1
				}
				if length, ok := step.Headers["Content-Length"]; ok {
					r.ContentLength, err = strconv.ParseInt(length, 10, 64)
					if err != nil {
						t.Fatal(err)
					}
				}
				for key, value := range step.Headers {
					r.Header.Set(key, value)
				}
				if step.LargeHeader > 0 {
					r.Header.Set("X-Large", strings.Repeat("x", step.LargeHeader))
				}
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				if w.Code != step.Status {
					t.Fatalf("step %d %s: status %d want %d", i, step.Path, w.Code, step.Status)
				}
				if step.JSON != nil {
					var got any
					if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(got, step.JSON) {
						t.Fatalf("step %d: got %v want %v", i, got, step.JSON)
					}
				}
			}
		})
	}
}
