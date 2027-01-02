package main

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// "Process scan interval": how often the watcher scans what sessions started (proc_watch.go). The
// one setting process tracking has, kept as process_scan_seconds; unset is 60, and any value is
// brought into 10–600.

const (
	procScanDefault = 60
	procScanMin     = 10
	procScanMax     = 600
)

func clampScanSeconds(n int) int { return min(max(n, procScanMin), procScanMax) }

// procScanSeconds is the interval in seconds, as it applies.
func procScanSeconds(s loopSettings) int {
	if s.ProcessScanSeconds == nil {
		return procScanDefault
	}
	return clampScanSeconds(*s.ProcessScanSeconds)
}

func procScanInterval(s loopSettings) time.Duration {
	return time.Duration(procScanSeconds(s)) * time.Second
}

// setScanSeconds sets the interval from what was typed: whole seconds, brought into range.
func setScanSeconds(s *loopSettings, typed string) error {
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(typed), "s"))
	if err != nil {
		return errors.New("enter whole seconds, from 10 to 600")
	}
	n = clampScanSeconds(n)
	s.ProcessScanSeconds = &n
	return nil
}

// procSettingsSection is the setting on the web Settings page.
func procSettingsSection(s loopSettings) map[string]any {
	f := controlField{ID: "process_scan", Label: "Process scan interval", Value: strconv.Itoa(procScanSeconds(s)), Source: "This machine", Editable: true,
		Help: "Seconds between looks at the processes and containers your sessions started (ptln ps). 10 to 600; a value outside is brought into range."}
	return map[string]any{"id": "sessions", "title": "Sessions", "fields": []controlField{f}}
}

// procScanShown is the settings popup's row value.
func procScanShown(s loopSettings) string {
	return "every " + strconv.Itoa(procScanSeconds(s)) + " s: what sessions started (ptln ps)"
}
