package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	eng "partyline.sh/partyline/internal/engine"
)

// Which model a session was started on, kept past the tab that started it.
//
// A pane's Spec carries LaunchModel while the pane lives, and the workspace file carries it across
// a restart. Reopening a session from the picker has neither: that Spec is rebuilt from the
// engine's own session store, which does not know what partyline asked for. So the model is also
// written here, keyed by the ENGINE'S OWN session id, and only when that id is known exactly:
//
//   - a pane launched under a session id with a model on it (a session reopened with a model
//     flag, a fork the engine reported, a reattach onto a known id, `ptln llms model`);
//   - claude: its prompt hook is given the session id, and the pane it runs in is found by
//     process (session_model_hook.go).
//
// The codex placeholder claim is NOT such a link: it pairs a pane with a thread by folder and
// start time, and a codex started by hand in the same folder can be the thread it finds. A
// claimed pane keeps its model in its own Spec and writes nothing here (Spec.Claimed). codex,
// opencode, gemini and antigravity report no id for a session partyline started fresh, so a
// fresh session of theirs never gets a record. There is no pairing by folder or time.
//
// A launch that names a different model for a session id replaces its record; nothing else
// changes one, and `ptln llms model <id> --clear` removes it. A session with no record here is reopened with no model
// flag: a later check will refuse a session on a model its folder does not allow, so an unknown
// model is the safe answer and a guessed one is not.

type launchModelRecord struct {
	Engine string    `json:"engine"`
	Dir    string    `json:"dir,omitempty"`
	Model  string    `json:"model"`
	At     time.Time `json:"at"`
}

func launchModelsPath() string { return filepath.Join(stateDir(), "session-models.json") }

// placeholderKey reports a key partyline made up for a pane whose session id it did not know: a
// fresh launch, a worktree fork, a keep-going relaunch. Nothing is stored under one.
func placeholderKey(key string) bool {
	return strings.HasPrefix(key, "new-") || strings.HasPrefix(key, "wt-") || strings.HasSuffix(key, "·kg")
}

// loadLaunchModelsFile reads the file as it is. damaged means it exists and is not the JSON it
// should be (truncated, hand-edited).
func loadLaunchModelsFile() (m map[string]launchModelRecord, damaged bool) {
	m = map[string]launchModelRecord{}
	b, err := os.ReadFile(launchModelsPath())
	if err != nil {
		return m, false
	}
	if json.Unmarshal(b, &m) != nil || m == nil {
		return map[string]launchModelRecord{}, true
	}
	return m, false
}

// readLaunchModels loads the records. A damaged file is set aside the first time anyone reads it
// and the person is told once; from then on there are no records, which callers treat as "no
// model known", never as a reason to guess one.
func readLaunchModels() map[string]launchModelRecord {
	m, damaged := loadLaunchModelsFile()
	if damaged {
		_ = withJobsFileLock(launchModelsPath()+".lock", setAsideDamagedLaunchModels)
	}
	return m
}

// setAsideDamagedLaunchModels moves a damaged store to `.corrupt-<time>`, so whatever is in it
// can be recovered by hand, and queues the notice. Called with the store's lock held; a second
// process that saw the same damage finds the file already gone and does nothing.
func setAsideDamagedLaunchModels() error {
	if _, damaged := loadLaunchModelsFile(); !damaged {
		return nil
	}
	path := launchModelsPath()
	aside := path + ".corrupt-" + time.Now().UTC().Format("20060102T150405.000000000Z")
	if err := os.Rename(path, aside); err != nil {
		return fmt.Errorf("model records are unreadable and could not be set aside: %w", err)
	}
	postNotice("model records were unreadable and were set aside as " + aside +
		"; sessions reopened from the picker start on their engine's default until relaunched with --model")
	showNotices(false)
	return nil
}

// updateLaunchModels changes the records under the store's lock: load, change, write to a
// uniquely named temp file, rename. A damaged file is set aside first; if it cannot be, nothing
// is written and the error says so. Records under placeholder keys, which an earlier build wrote
// and nothing reads, are dropped.
func updateLaunchModels(change func(m map[string]launchModelRecord) bool) error {
	path := launchModelsPath()
	return withJobsFileLock(path+".lock", func() error {
		if err := setAsideDamagedLaunchModels(); err != nil {
			return err
		}
		m, _ := loadLaunchModelsFile()
		changed := change(m)
		for key := range m {
			if placeholderKey(key) {
				delete(m, key)
				changed = true
			}
		}
		if !changed {
			return nil
		}
		b, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		return writeJobsAtomic(path, b)
	})
}

// setLaunchModel writes one session id's record. A record that already names this model is left
// alone; one that names another model is replaced: the launch being recorded is the newer fact.
func setLaunchModel(sessionID string, sp Spec) error {
	if sessionID == "" || sp.LaunchModel == "" || len(sp.Argv) == 0 {
		return nil
	}
	if readLaunchModels()[sessionID].Model == sp.LaunchModel {
		return nil
	}
	engine := filepath.Base(sp.Argv[0])
	if spec, ok := eng.ForProgram(engine); ok {
		engine = spec.Name
	}
	return updateLaunchModels(func(m map[string]launchModelRecord) bool {
		m[sessionID] = launchModelRecord{Engine: engine, Dir: sp.Dir, Model: sp.LaunchModel, At: time.Now()}
		return true
	})
}

// clearLaunchModel removes a session id's record.
func clearLaunchModel(sessionID string) error {
	return updateLaunchModels(func(m map[string]launchModelRecord) bool {
		_, had := m[sessionID]
		delete(m, sessionID)
		return had
	})
}

// recordLaunchModel notes the model of a spec whose key is the engine's own session id. Called
// wherever a pane is tagged. Not recorded: a pane under a placeholder key (its Spec carries the
// model, and its session id arrives later, exactly, or not at all), and a pane whose key came
// from the codex claim (a pairing, not a fact).
func recordLaunchModel(sp Spec) error {
	if placeholderKey(sp.Key) || sp.Claimed {
		return nil
	}
	return setLaunchModel(sp.Key, sp)
}

// launchModelOf is the model recorded for a session id, "" when there is none.
func launchModelOf(id string) string { return readLaunchModels()[id].Model }

// recordedLaunchModel is the model partyline started this session on, "" when it has no record
// under this session's own id for this session's engine.
func recordedLaunchModel(s aiSession) string {
	if rec, ok := readLaunchModels()[s.ID]; ok && s.ID != "" && rec.Engine == s.Tool {
		return rec.Model
	}
	return ""
}
