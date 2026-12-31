package main

import (
	"fmt"
	"testing"
	"time"
)

// Scans run at the Process scan interval, not every tick; the interval is brought into 10–600; a
// value saved on the web Settings page reaches the watcher's next scan.

func TestProcScansAtTheIntervalNotEveryTick(t *testing.T) {
	var ran []time.Duration
	every := 60 * time.Second
	tk := &procTicker{every: func() time.Duration { return every }, run: func(now time.Time) { ran = append(ran, now.Sub(procBase)) }}
	for at := time.Duration(0); at <= 3*time.Minute; at += watcherTick {
		tk.tick(procBase.Add(at))
	}
	want := []time.Duration{0, time.Minute, 2 * time.Minute, 3 * time.Minute}
	if fmt.Sprint(ran) != fmt.Sprint(want) {
		t.Fatalf("scanned at %v, want %v", ran, want)
	}
	every = 10 * time.Second // changed between scans: the next one comes sooner
	tk.tick(procBase.Add(3*time.Minute + 10*time.Second))
	if len(ran) != 5 {
		t.Fatalf("a shorter interval did not reach the next scan: %v", ran)
	}
}

func TestProcScanIntervalClamps(t *testing.T) {
	for typed, want := range map[string]int{"5": 10, "9000": 600, "90": 90, " 30s ": 30} {
		var s loopSettings
		if err := setScanSeconds(&s, typed); err != nil || procScanSeconds(s) != want {
			t.Errorf("%q: %d %v, want %d", typed, procScanSeconds(s), err, want)
		}
	}
	if procScanSeconds(loopSettings{}) != 60 {
		t.Error("unset is not 60")
	}
	raw := 3
	if got := procScanInterval(loopSettings{ProcessScanSeconds: &raw}); got != 10*time.Second {
		t.Errorf("a stored 3 applies as %v", got)
	}
	if err := setScanSeconds(&loopSettings{}, "soon"); err == nil {
		t.Error("words were taken as seconds")
	}
}

func TestProcScanIntervalSavedOnTheWebReachesTheWatcher(t *testing.T) {
	p := fixtureControl(t)
	s, _ := loadSettings()
	body := fmt.Sprintf(`{"revision":%q,"changes":{"process_scan":"15"}}`, controlRevision(s))
	if w := controlTestRequest(p, "POST", "/api/settings/update", body, true); w.Code != 200 {
		t.Fatalf("status %d %s", w.Code, w.Body.String())
	}
	got := controlTestRequest(p, "GET", "/api/settings", "", true).Body.String()
	if !contains(got, `"id":"process_scan"`) || !contains(got, `"value":"15"`) {
		t.Fatalf("settings page: %s", got)
	}
	// The watcher's tick reads the settings for the interval each time.
	ran := 0
	tk := &procTicker{every: func() time.Duration { s, _ := loadSettings(); return procScanInterval(s) }, run: func(time.Time) { ran++ }}
	tk.tick(procBase)
	tk.tick(procBase.Add(15 * time.Second))
	if ran != 2 {
		t.Fatalf("scans %d: the saved 15 s did not reach the watcher", ran)
	}
}

func TestProcScanIntervalInTheSettingsPopup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var saved loopSettings
	m := newSettingsModel(loopSettings{}, func(s loopSettings) error { saved = s; return nil })
	rows := m.rows()
	m.sel = len(rows) - 1
	if rows[m.sel].kind != rowScan || !contains(settingsShown(m.s, rows[m.sel]), "every 60 s") {
		t.Fatalf("last row: %+v %q", rows[m.sel], settingsShown(m.s, rows[m.sel]))
	}
	m, _ = settingsKey(m, "enter")
	m.in.SetValue("700")
	m, _ = settingsKey(m, "enter")
	if procScanSeconds(saved) != 600 || m.edit {
		t.Fatalf("saved %v edit=%v err=%q", saved.ProcessScanSeconds, m.edit, m.err)
	}
}
