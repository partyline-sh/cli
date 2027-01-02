package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// The read block for claude: what a claude session started outside a data boundary is given so
// it cannot read the boundary's files. The form is the one measured on a real claude (section 2
// of docs/plans/data-boundaries-measurements.md), and nothing else: a permission deny rule for
// Read and for Edit on each path, written with TWO leading slashes (with one the rule did not
// match), and claude's own sandbox with the same paths in denyRead. Both halves are needed: the
// rules cover the file tools, the sandbox covers what Bash starts.

// claudeBlockOnLinux: the form was measured on macOS only. While this is false a claude session
// that would need the block is not started on Linux. A measurement there flips it.
const claudeBlockOnLinux = false

// claudeBlockModes are the permission modes the block was measured in.
var claudeBlockModes = []string{"default", "bypassPermissions"}

// claudeSandbox is claude's sandbox settings, in the measured order. It is the shape the loop
// builder already uses for ~/.partyline (builderSettings).
type claudeSandbox struct {
	Enabled                  bool `json:"enabled"`
	FailIfUnavailable        bool `json:"failIfUnavailable"`
	AllowUnsandboxedCommands bool `json:"allowUnsandboxedCommands"`
	Filesystem               struct {
		DenyRead   []string `json:"denyRead"`
		AllowWrite []string `json:"allowWrite"`
	} `json:"filesystem"`
	Network struct {
		AllowLocalBinding bool     `json:"allowLocalBinding"`
		AllowedDomains    []string `json:"allowedDomains"`
	} `json:"network"`
}

// measuredClaudeSandbox is the sandbox block as measured, with nothing denied yet: writes and
// the network as open as the builder's.
func measuredClaudeSandbox() claudeSandbox {
	s := claudeSandbox{Enabled: true, FailIfUnavailable: true}
	s.Filesystem.DenyRead, s.Filesystem.AllowWrite = []string{}, []string{"~"}
	s.Network.AllowLocalBinding, s.Network.AllowedDomains = true, []string{"*"}
	return s
}

// claudeBlockSettings is settings (a --settings JSON object, "" for none) with the read block
// for paths added: everything already in it is kept. goos is the system claude will run on. It
// refuses what was not measured or cannot be merged, and says which.
func claudeBlockSettings(goos, settings string, paths []string) (string, error) {
	if goos != "darwin" && !(goos == "linux" && claudeBlockOnLinux) {
		return "", fmt.Errorf("the settings that keep a boundary's files from claude were measured on macOS only, so on %s claude is not started outside a boundary while one exists", goos)
	}
	doc := map[string]json.RawMessage{}
	if settings != "" {
		if json.Unmarshal([]byte(settings), &doc) != nil || doc == nil {
			return "", fmt.Errorf("its --settings is not a JSON object written on the command line, so the rules that keep a boundary's files from it cannot be added")
		}
	}
	perms := map[string]json.RawMessage{}
	if raw, ok := doc["permissions"]; ok && (json.Unmarshal(raw, &perms) != nil || perms == nil) {
		return "", fmt.Errorf("its --settings has permissions that cannot be read, so the rules that keep a boundary's files from it cannot be added")
	}
	if _, ok := perms["defaultMode"]; ok {
		return "", fmt.Errorf("its --settings names a permission mode (permissions.defaultMode); name it with --permission-mode, which partyline can read (%s)", strings.Join(claudeBlockModes, " or "))
	}
	var deny []string
	if raw, ok := perms["deny"]; ok && json.Unmarshal(raw, &deny) != nil {
		return "", fmt.Errorf("its --settings has a permissions.deny list that cannot be read, so the rules that keep a boundary's files from it cannot be added")
	}
	sandbox := measuredClaudeSandbox()
	if raw, ok := doc["sandbox"]; ok {
		var have claudeSandbox
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		err := dec.Decode(&have)
		kept := have.Filesystem.DenyRead
		have.Filesystem.DenyRead = []string{}
		if err != nil || !reflect.DeepEqual(have, sandbox) {
			return "", fmt.Errorf("its --settings has its own sandbox block, which is not the one the read block was measured with, so the two cannot be merged")
		}
		sandbox.Filesystem.DenyRead = kept
	}
	for _, p := range paths {
		if strings.ContainsAny(p, "*?[]{}()\\\n\r") || !strings.HasPrefix(p, "/") {
			return "", fmt.Errorf("the boundary path %q has a character that means something in a permission rule, a form that was not measured", p)
		}
		// "//" + the path without its own slash: an absolute path in a permission rule.
		for _, rule := range []string{"Read(/" + p + "/**)", "Edit(/" + p + "/**)"} {
			if !slices.Contains(deny, rule) {
				deny = append(deny, rule)
			}
		}
		if !slices.Contains(sandbox.Filesystem.DenyRead, p) {
			sandbox.Filesystem.DenyRead = append(sandbox.Filesystem.DenyRead, p)
		}
	}
	perms["deny"], _ = json.Marshal(deny)
	doc["permissions"], _ = json.Marshal(perms)
	doc["sandbox"], _ = json.Marshal(sandbox)
	out, err := json.Marshal(doc)
	return string(out), err
}

// claudeBlockArgv is argv (a claude command) with the read block for paths: its --settings
// merged or added, and its permission mode one the block was measured in and written the way it
// was measured (--permission-mode default or bypassPermissions).
func claudeBlockArgv(goos string, argv, paths []string) ([]string, error) {
	out := slices.Clone(argv)
	if slices.Contains(out, "--restricted") {
		return nil, fmt.Errorf("it is started with --restricted, which ignores settings, so the rules that keep a boundary's files from it would not apply")
	}
	mode, doubt := eng.ClaudePermissionMode(out)
	switch {
	case doubt != "":
		return nil, fmt.Errorf("its permission mode cannot be read (%s), and the rules that keep a boundary's files from claude were measured in the modes %s only", doubt, strings.Join(claudeBlockModes, " and "))
	case mode != "" && !slices.Contains(claudeBlockModes, mode):
		return nil, fmt.Errorf("it would start in the permission mode %s, and the rules that keep a boundary's files from claude were measured in the modes %s only", mode, strings.Join(claudeBlockModes, " and "))
	}
	if i := slices.Index(out, "--dangerously-skip-permissions"); i >= 0 && !slices.Contains(out[:i], "--") {
		out = slices.Replace(out, i, i+1, "--permission-mode", "bypassPermissions") // the measured spelling of the same mode
	}
	flags := eng.ClaudeSettingsFlags(out)
	settings := ""
	switch {
	case len(flags) > 1:
		return nil, fmt.Errorf("it has more than one --settings, so the rules that keep a boundary's files from it cannot be merged into them")
	case len(flags) == 1 && out[flags[0]] == "--settings" && flags[0]+1 < len(out):
		settings = out[flags[0]+1]
	case len(flags) == 1:
		settings = strings.TrimPrefix(out[flags[0]], "--settings=")
	}
	if len(flags) == 1 && !strings.HasPrefix(strings.TrimSpace(settings), "{") {
		return nil, fmt.Errorf("its --settings names a file, so the rules that keep a boundary's files from it cannot be merged into it; give the settings as JSON on the command line")
	}
	merged, err := claudeBlockSettings(goos, settings, paths)
	if err != nil {
		return nil, err
	}
	var add []string
	switch {
	case len(flags) == 1 && out[flags[0]] == "--settings":
		out[flags[0]+1] = merged
	case len(flags) == 1:
		out[flags[0]] = "--settings=" + merged
	default:
		add = []string{"--settings", merged}
	}
	if mode == "" {
		add = append(add, "--permission-mode", "default")
	}
	end := slices.Index(out, "--") // nothing after `--` is an option
	if end < 0 {
		end = len(out)
	}
	return slices.Insert(out, end, add...), nil
}
