package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

type controlField struct {
	ID       string              `json:"id"`
	Label    string              `json:"label"`
	Value    string              `json:"value"`
	Source   string              `json:"source"`
	Help     string              `json:"help"`
	Options  []map[string]string `json:"options,omitempty"`
	Editable bool                `json:"editable"`
}

func controlRevision(s loopSettings) string { b, _ := json.Marshal(s); return briefHash(string(b)) }
func settingsModelWeb(s loopSettings) map[string]any {
	field := func(id, label, value, help string, options ...string) controlField {
		f := controlField{ID: id, Label: label, Value: value, Help: help, Editable: true, Source: "This machine"}
		for _, o := range options {
			v, l, _ := strings.Cut(o, "|")
			f.Options = append(f.Options, map[string]string{"value": v, "label": l})
		}
		return f
	}
	mode := s.Mode
	if mode == "" {
		mode = "standard"
	}
	surface := s.PreviewSurface
	if surface == "" {
		surface = "auto"
	}
	slots := []string{}
	for _, slot := range s.Reviewers {
		slots = append(slots, strings.Join(slot, ", "))
	}
	floor := 15
	if s.UsageAutoMinLeft != nil {
		floor = *s.UsageAutoMinLeft
	}
	bools := []string{"true|Yes", "false|No"}
	loops := []controlField{
		field("mode", "Default review", mode, "Quick is available only through an explicit low-risk run configuration.", "standard|Standard", "strict|Strict"),
		field("builder", "Builders", strings.Join(s.Builder, ", "), "Enter engine:model:effort, with alternatives separated by commas."),
		field("reviewers", "Reviewers", strings.Join(slots, "; "), "Separate independent reviewers with a semicolon. Use commas for alternatives within a slot."),
		field("failover", "Try alternatives on limits", strconv.FormatBool(!s.NoFailover), "Only approved alternatives are used.", bools...),
		field("arbiter", "Tie-break reviewer", s.Arbiter, "Use a model independent of the builder and primary reviewers. Clear to disable the batch arbiter."),
		field("ask_me", "Ask before approval", strconv.FormatBool(s.AskMe), "Require a person to approve plans and decide unresolved disputes.", bools...),
		field("floor", "Minimum allowance left", strconv.Itoa(floor), "Pause automatic backlog starts below this percentage."),
	}
	display := []controlField{field("preview_surface", "Session previews", surface, "Auto publishes charts to the web and keeps quick questions in the active terminal. Scripted cards stay isolated.", "auto|Auto", "web|Web when available", "native|Terminal and viewer")}
	return map[string]any{"revision": controlRevision(s), "sections": []any{map[string]any{"id": "loops", "title": "Loop defaults", "fields": loops}, map[string]any{"id": "presentation", "title": "Show and Ask", "fields": display}, map[string]any{"id": "worker", "title": "Worker privacy", "fields": []controlField{field("share_worker_health", "Share worker health", strconv.FormatBool(s.ShareWorkerHealth), "Send loop counts, last browser test and cleanup failures to the paired coordinator. Excludes project names, prompts and logs.", bools...)}}, procSettingsSection(s)}}
}

func updateControlSettings(s *loopSettings, changes map[string]string) error {
	split := func(raw string) ([]string, error) {
		if raw == "" {
			return nil, nil
		}
		list := strings.Split(raw, ",")
		for i, v := range list {
			list[i] = strings.TrimSpace(v)
			if list[i] == "" {
				return nil, errors.New("empty model entry")
			}
		}
		return list, nil
	}
	for id, value := range changes {
		v := strings.TrimSpace(value)
		if len(v) > 4096 || strings.ContainsAny(v, "\r\n\x00") {
			return errors.New("invalid setting")
		}
		switch id {
		case "mode":
			if v != "standard" && v != "strict" {
				return errors.New("choose Standard or Strict")
			}
			s.Mode = v
		case "share_worker_health":
			if v != "true" && v != "false" {
				return errors.New("invalid toggle")
			}
			s.ShareWorkerHealth = v == "true"
		case "preview_surface":
			if v != "auto" && v != "native" && v != "web" {
				return errors.New("invalid preview destination")
			}
			s.PreviewSurface = v
		case "builder":
			list, err := split(v)
			if err != nil {
				return err
			}
			s.Builder = list
		case "reviewers":
			s.Reviewers = nil
			if v != "" {
				for _, group := range strings.Split(v, ";") {
					list, err := split(group)
					if err != nil || len(list) == 0 {
						return errors.New("empty reviewer slot")
					}
					s.Reviewers = append(s.Reviewers, list)
				}
			}
		case "arbiter":
			s.Disputes = ""
			s.Arbiter = v
			if v != "" {
				s.Disputes = "arbiter"
			}
		case "failover", "ask_me":
			if v != "true" && v != "false" {
				return errors.New("invalid toggle")
			}
			if id == "failover" {
				s.NoFailover = v == "false"
			} else {
				s.AskMe = v == "true"
			}
		case "process_scan":
			if err := setScanSeconds(s, v); err != nil {
				return err
			}
		case "floor":
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 100 {
				return errors.New("enter a percentage from 0 to 100")
			}
			s.UsageAutoMinLeft = &n
		default:
			return fmt.Errorf("unknown setting")
		}
	}
	if s.Mode == "strict" {
		if err := (&loopConfig{Mode: s.Mode, Reviewers: s.Reviewers}).validateMode(); err != nil {
			return err
		}
	}
	if err := s.validate(); err != nil {
		return errors.New("check your engine, model and current loop settings")
	}
	return nil
}

var errControlConflict = errors.New("settings changed since you loaded this page. Refresh before editing")

func settingsWebRoutes(p *localPage) {
	p.read("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		s, err := loadSettings()
		if err != nil {
			http.Error(w, "Settings unavailable", 503)
			return
		}
		controlJSON(w, settingsModelWeb(s))
	})
	p.change("/api/settings/update", func(w http.ResponseWriter, r *http.Request) {
		var a struct {
			Revision string            `json:"revision"`
			Changes  map[string]string `json:"changes"`
			Preview  bool              `json:"preview"`
		}
		if !controlInput(w, r, &a) {
			return
		}
		var response map[string]any
		var invalid error
		err := withSettingsLock(func() error {
			s, err := loadSettings()
			if err != nil {
				return err
			}
			if !same(a.Revision, controlRevision(s)) {
				return errControlConflict
			}
			if invalid = updateControlSettings(&s, a.Changes); invalid != nil {
				return invalid
			}
			response = settingsModelWeb(s)
			if a.Preview {
				response["revision"] = a.Revision
				response["impact"] = "Changes affect new batches and preview requests. Existing approved batch model choices stay unchanged. The approval preference also affects waiting decisions."
				return nil
			}
			return writeSettings(s)
		})
		switch {
		case invalid != nil:
			http.Error(w, invalid.Error(), 400)
		case errors.Is(err, errControlConflict):
			http.Error(w, err.Error(), 409)
		case err != nil:
			http.Error(w, "Could not save settings", 500)
		default:
			controlJSON(w, response)
		}
	})
}
