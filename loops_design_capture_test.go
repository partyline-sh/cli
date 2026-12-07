package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
)

var loopsCaptureDir = flag.String("loops-capture", "", "capture the implemented Loops screens as ANSI")
var loopsCaptureHome = flag.String("loops-capture-home", "", "isolated saved-state copy for visual capture")

// Optional visual evidence from an isolated copy of saved records, never the
// person's live state. Both captures use the production View, not mockup code.
func TestBuiltLoopsCapture(t *testing.T) {
	if *loopsCaptureDir == "" {
		t.Skip("visual capture is opt-in")
	}
	if *loopsCaptureHome == "" {
		t.Fatal("capture needs an isolated state copy")
	}
	useTheme(t, "Midnight")
	t.Setenv("HOME", copyLoopsCapture(t, *loopsCaptureHome))
	m := newTabModel(tabActions{rows: tabRows, detail: tabDetailText, now: time.Now})
	m.w, m.h = 150, 45
	m.col = tabDone
	m.selectCard()

	board := m.View().Content
	var planned string
	for _, row := range m.rows {
		if row.Section == tabPlanned {
			planned = tabEditTarget(row)
			break
		}
	}
	if planned == "" {
		t.Fatal("capture copy has no queued step")
	}
	view, err := loopEditRead(planned)
	if err != nil {
		t.Fatal(err)
	}
	m.editor = newTabLoopEditor(view)
	for name, screen := range map[string]string{"cli-board-150x45": board, "cli-editor-150x45": m.View().Content} {
		if len(strings.Split(screen, "\n")) != 45 {
			t.Fatal("capture height changed")
		}
		for _, line := range strings.Split(screen, "\n") {
			if ansix.StringWidth(line) > 150 {
				t.Fatal("capture width overflow")
			}
		}
		if err := os.MkdirAll(*loopsCaptureDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(*loopsCaptureDir, name+".ans"), []byte(screen), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(*loopsCaptureDir, name+".txt"), []byte(ansix.Strip(screen)), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func copyLoopsCapture(t *testing.T, source string) string {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(source, ".partyline", "loops")
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		name := entry.Name()
		if name != "run.json" && name != "batch.json" && name != "events.jsonl" && name != "pr-checks.json" && !(strings.HasPrefix(name, "brief-") && strings.HasSuffix(name, ".md")) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		target := filepath.Join(home, ".partyline", "loops", rel)
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return home
}
