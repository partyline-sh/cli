package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Previews contain data only. Native cards and live apps keep their own isolation.
type previewBlock struct {
	Kind  string `json:"kind" jsonschema:"heading, text, metric, toggle, button or disclosure"`
	Label string `json:"label" jsonschema:"Short visible label"`
	Value string `json:"value,omitempty" jsonschema:"Metric value, disclosure content or local simulated result after clicking a button"`
}

func (v previewVariant) valid() bool {
	if !panelText(v.Label, 60) || len(v.Body) > 8192 || len(v.Blocks) > 16 || (len(v.Blocks) == 0 && strings.TrimSpace(v.Body) == "") {
		return false
	}
	for _, b := range v.Blocks {
		if !panelText(b.Label, 160) || len(b.Value) > 600 {
			return false
		}
		switch b.Kind {
		case "button", "metric", "disclosure":
			if strings.TrimSpace(b.Value) == "" {
				return false
			}
		case "heading", "text", "toggle":
			if b.Value != "" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

type previewVariant struct {
	Blocks []previewBlock `json:"blocks,omitempty" jsonschema:"Up to 16 interactive mockup components, no HTML or scripts"`
	Label  string         `json:"label"`
	Body   string         `json:"body"`
}
type webPreview struct {
	ID       string           `json:"id"`
	Session  string           `json:"session"`
	Created  time.Time        `json:"created_at"`
	Revision int              `json:"revision"`
	Status   string           `json:"status"`
	Title    string           `json:"title"`
	Kind     string           `json:"kind"`
	Body     string           `json:"body,omitempty"`
	Chart    *panelChart      `json:"chart,omitempty"`
	Table    *panelTable      `json:"table,omitempty"`
	Variants []previewVariant `json:"variants,omitempty"`
	Options  []string         `json:"options,omitempty"`
	Option   string           `json:"option,omitempty"`
	Comment  string           `json:"comment,omitempty"`
}
type previewFile struct {
	Items []webPreview      `json:"items"`
	Keys  map[string]string `json:"keys"`
}

func previewStore(update func(*previewFile) error) ([]webPreview, error) {
	dir := filepath.Join(stateDir(), "previews")
	if update == nil {
		if _, err := os.Stat(filepath.Join(dir, "items.json")); os.IsNotExist(err) {
			return []webPreview{}, nil
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "items.json")
	s := previewFile{Items: []webPreview{}, Keys: map[string]string{}}
	if err = readJobsJSON(path, &s); err != nil {
		return nil, err
	}
	if s.Keys == nil {
		s.Keys = map[string]string{}
	}
	now := time.Now()
	dirty := false
	s.Items = slices.DeleteFunc(s.Items, func(v webPreview) bool {
		if now.Sub(v.Created) < 7*24*time.Hour {
			return false
		}
		dirty = true
		return true
	})
	for i := range s.Items {
		v := &s.Items[i]
		if v.Status == "pending" && now.Sub(v.Created) > 24*time.Hour {
			v.Status = "expired"
			dirty = true
		}
	}
	if update != nil {
		if err = update(&s); err != nil {
			return nil, err
		}
		dirty = true
	}
	if dirty {
		for key, id := range s.Keys {
			if !slices.ContainsFunc(s.Items, func(v webPreview) bool { return v.ID == id }) {
				delete(s.Keys, key)
			}
		}
		if err = writeJobsJSON(path, s); err != nil {
			return nil, err
		}
	}
	return s.Items, nil
}

func publishPreview(v webPreview, key string) (webPreview, error) {
	id, err := localPageSecret()
	if err != nil {
		return v, err
	}
	v.ID = id[:24]
	v.Revision = 1
	v.Created = time.Now().UTC()
	v.Status = "reference"
	if len(v.Options) > 0 {
		v.Status = "pending"
	}
	_, err = previewStore(func(s *previewFile) error {
		if key != "" {
			for i := range s.Items {
				old := &s.Items[i]
				if old.ID == s.Keys[key] {
					v.Revision = old.Revision + 1
					if old.Status == "pending" {
						old.Status = "replaced"
					}
					break
				}
			}
			s.Keys[key] = v.ID
		}
		for len(s.Items) >= 48 {
			i := len(s.Items) - 1
			for i >= 0 && s.Items[i].Status == "pending" {
				i--
			}
			if i < 0 {
				return errors.New("all preview slots are awaiting feedback")
			}
			s.Items = slices.Delete(s.Items, i, i+1)
		}
		s.Items = append([]webPreview{v}, s.Items...)
		return nil
	})
	return v, err
}

type previewReply struct {
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Option   string `json:"option"`
	Comment  string `json:"comment"`
}

func respondPreview(a previewReply, cancel bool) error {
	_, err := previewStore(func(s *previewFile) error {
		for i := range s.Items {
			v := &s.Items[i]
			if v.ID != a.ID || v.Revision != a.Revision || v.Status != "pending" {
				continue
			}
			if cancel {
				v.Status = "expired"
				return nil
			}
			if !slices.Contains(v.Options, a.Option) || len(a.Comment) > 4096 || strings.IndexByte(a.Comment, 0) >= 0 {
				return errors.New("invalid answer")
			}
			v.Status = "answered"
			v.Option = a.Option
			v.Comment = a.Comment
			return nil
		}
		return errors.New("this decision is no longer pending")
	})
	return err
}
func previewRoutes(p *localPage) {
	p.read("/api/previews", func(w http.ResponseWriter, r *http.Request) {
		items, err := previewStore(nil)
		if err != nil {
			http.Error(w, "Preview history unavailable", 503)
			return
		}
		controlJSON(w, map[string]any{"previews": items})
	})
	p.change("/api/previews/respond", func(w http.ResponseWriter, r *http.Request) {
		var a previewReply
		if !controlInput(w, r, &a) {
			return
		}
		if err := respondPreview(a, false); err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		controlJSON(w, map[string]string{"status": "answered"})
	})
}

func webSurface(pane string, question bool) bool {
	s, err := loadSettings()
	if err != nil || s.PreviewSurface == "native" {
		return false
	}
	if s.PreviewSurface != "web" && question {
		owner, err := panelPane(pane)
		if err != nil {
			return false
		}
		if _, ok := panelClient(owner.Window, false); ok {
			return false
		}
	}
	_, live := liveLocalPage()
	return live && boundaryOff("sharing a preview", "preview history", chatSelfDirs()...) == nil
}

func sendWebPreview(ctx context.Context, pane string, v webPreview, key string, review bool) (string, error) {
	owner, err := panelPane(pane)
	if err != nil {
		return "", err
	}
	v.Session = pane
	if key != "" {
		key = briefHash(pane + "|" + owner.PID + "|" + key)
	}
	v, err = publishPreview(v, key)
	if err != nil {
		return "", err
	}
	if v.Status == "reference" {
		return fmt.Sprintf("Published in Partyline web → Previews (/previews?preview=%s), revision %d. This does not confirm it was viewed.", v.ID, v.Revision), nil
	}
	defer respondPreview(previewReply{ID: v.ID, Revision: v.Revision}, true)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
			current, err := panelPane(pane)
			if err != nil || current != owner {
				return panelDismissed, nil
			}
			items, err := previewStore(nil)
			if err != nil {
				return "", err
			}
			i := slices.IndexFunc(items, func(item webPreview) bool { return item.ID == v.ID && item.Revision == v.Revision })
			if i < 0 {
				return panelDismissed, nil
			}
			item := items[i]
			if item.Status == "pending" {
				continue
			}
			if item.Status != "answered" {
				return panelDismissed, nil
			}
			if review {
				if len(item.Variants) > 0 {
					b, _ := json.Marshal(previewReply{item.ID, item.Revision, item.Option, item.Comment})
					return string(b), nil
				}
				decision := "request_changes"
				if item.Option == "Approve" {
					decision = "approved"
				}
				return decisionText(decision, item.Comment), nil
			}
			if item.Comment != "" {
				return item.Option + "\n" + item.Comment, nil
			}
			return item.Option, nil
		}
	}
}
