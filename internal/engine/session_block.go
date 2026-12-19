package engine

import (
	"path/filepath"
	"strings"
)

// What an engine's command line says about the controls a read block rests on (a data boundary
// keeps its files from sessions started outside it). Like the model flags, these are read, never
// guessed: anything that could change the control and cannot be read for certain is doubt.

// ClaudePermissionMode is the permission mode claude's argv starts it in: the value of
// --permission-mode, "bypassPermissions" for --dangerously-skip-permissions, "" when argv names
// none. doubt: argv names a mode in a way that cannot be read (no value, two different modes).
func ClaudePermissionMode(argv []string) (mode, doubt string) {
	set := func(m string) {
		if mode != "" && mode != m && doubt == "" {
			doubt = "it names two permission modes, " + mode + " and " + m
		}
		mode = m
	}
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		if a == "--" {
			break
		}
		next, hasNext := "", i+1 < len(argv)
		if hasNext {
			next = argv[i+1]
		}
		switch name, value := flagValue(a, next); name {
		case "--permission-mode":
			if value == "" || strings.HasPrefix(value, "-") || a == name && !hasNext {
				return mode, "--permission-mode has no value"
			}
			set(value)
		case "--dangerously-skip-permissions":
			set("bypassPermissions")
		}
	}
	return mode, doubt
}

// ClaudeSettingsFlags are the positions in argv of claude's --settings flags, in either
// spelling (--settings value, --settings=value).
func ClaudeSettingsFlags(argv []string) (at []int) {
	for i := 1; i < len(argv); i++ {
		if argv[i] == "--" {
			break
		}
		if argv[i] == "--settings" || strings.HasPrefix(argv[i], "--settings=") {
			at = append(at, i)
		}
	}
	return at
}

// CodexProfileDefeat names the first word of a codex command that would switch off, or replace,
// a permissions profile passed with -c: a sandbox mode given as a FLAG (measured: -s switches a
// profile's deny rule off; a sandbox mode set in config does not), the flags that turn the
// sandbox off, a config profile (-p/--profile, or -c profile=), --add-dir (not measured next to a
// profile), --enable/--disable (a feature switch), and a -c/--config override of sandbox_mode,
// sandbox_permissions, default_permissions, permissions.* or features.*: none of those was
// measured beside the profile. "" means it found none. It
// reads with the scans the model flags use: both spellings, a value attached to a short flag,
// and a group of short flags that may include -s are all reported.
func CodexProfileDefeat(argv []string) string {
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		if a == "--" {
			break
		}
		next := ""
		if i+1 < len(argv) {
			next = argv[i+1]
		}
		switch name, value := codexFlag(a, next); name {
		case "-s", "--sandbox", "--full-auto", "--dangerously-bypass-approvals-and-sandbox", "--yolo", "-p", "--profile", "--add-dir", "--enable", "--disable":
			return name
		case "-c", "--config":
			key, _, _ := strings.Cut(value, "=")
			key = strings.TrimSpace(key)
			for _, k := range []string{"sandbox_mode", "sandbox_permissions", "default_permissions", "permissions", "profile", "features"} {
				if key == k || strings.HasPrefix(key, k+".") {
					return "config override " + key
				}
			}
		default:
			if groupedShortModel(a, []string{"-s"}) {
				return a + ", which may be a group of short flags that includes -s"
			}
		}
	}
	return ""
}

// CodexImages are the files a codex command attaches with -i/--image, each made absolute against
// dir: every word after the flag up to the next flag (codex takes several, and commas between
// them), in every spelling (-i a, -ia, --image a, --image=a). A word that is not a file is
// listed too; the caller only asks where each one lies.
func CodexImages(argv []string, dir string) []string {
	var out []string
	add := func(value string) {
		for _, p := range strings.Split(value, ",") {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			if !filepath.IsAbs(p) {
				p = filepath.Join(dir, p)
			}
			out = append(out, filepath.Clean(p))
		}
	}
	taking := false
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "--":
			return out
		case !strings.HasPrefix(a, "-"):
			if taking {
				add(a)
			}
			continue
		}
		taking = false
		switch {
		case a == "-i" || a == "--image":
			taking = true
		case strings.HasPrefix(a, "--image="):
			add(a[len("--image="):])
		case len(a) > 2 && strings.HasPrefix(a, "-i") && !strings.HasPrefix(a, "--"):
			add(strings.TrimPrefix(a[2:], "="))
		}
	}
	return out
}
