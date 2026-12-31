package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The person's own claude settings and the read block.
//
// The block is settings partyline passes when it starts claude (claude_readblock.go): deny rules
// for the file tools, and claude's sandbox for what Bash starts. Claude merges them with the
// person's own settings files, which partyline does not rewrite. Some of what those files can
// say weakens the Bash half or adds to what the session may read. `ptln boundary check` names
// each such file and setting; it changes nothing.

// claudeManagedSettings is where an organisation's managed settings live. A variable for tests.
var claudeManagedSettings = func() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/ClaudeCode/managed-settings.json"
	}
	return "/etc/claude-code/managed-settings.json"
}

// claudeSettingsFiles is every settings file a claude started in dir merges: user, project,
// managed.
func claudeSettingsFiles(dir string) []string {
	user := configHome("claude")
	return []string{filepath.Join(user, "settings.json"), filepath.Join(user, "settings.local.json"),
		filepath.Join(dir, ".claude", "settings.json"), filepath.Join(dir, ".claude", "settings.local.json"), claudeManagedSettings()}
}

// claudeSettingsWarnings is one line for each setting, in the files a claude started in dir
// merges, that can weaken the read block for the protected paths.
func claudeSettingsWarnings(dir string, protected []string) []string {
	var out []string
	for _, file := range claudeSettingsFiles(dir) {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var s struct {
			Sandbox struct {
				ExcludedCommands []string `json:"excludedCommands"`
				Filesystem       struct {
					AllowRead []string `json:"allowRead"`
				} `json:"filesystem"`
			} `json:"sandbox"`
			Permissions struct {
				AdditionalDirectories []string `json:"additionalDirectories"`
				Allow                 []string `json:"allow"`
			} `json:"permissions"`
		}
		if json.Unmarshal(data, &s) != nil {
			out = append(out, file+" cannot be read as JSON, so what it allows is not known")
			continue
		}
		if len(s.Sandbox.ExcludedCommands) > 0 {
			out = append(out, file+" sets sandbox.excludedCommands ("+strings.Join(s.Sandbox.ExcludedCommands, ", ")+"): those commands run outside claude's sandbox, which is the half of the read block that covers what Bash starts")
		}
		if len(s.Sandbox.Filesystem.AllowRead) > 0 {
			out = append(out, file+" sets sandbox.filesystem.allowRead ("+strings.Join(s.Sandbox.Filesystem.AllowRead, ", ")+"), which was not measured beside the read block's denyRead")
		}
		if len(s.Permissions.AdditionalDirectories) > 0 {
			out = append(out, file+" sets permissions.additionalDirectories ("+strings.Join(s.Permissions.AdditionalDirectories, ", ")+"), which gives a session more folders than the one it starts in")
		}
		for _, rule := range s.Permissions.Allow {
			for _, p := range protected {
				if strings.Contains(rule, p) {
					out = append(out, file+" has the allow rule "+rule+", which names a path inside a boundary")
				}
			}
		}
	}
	return out
}

// claudeTranscriptFolders is, for the working trees in trees, claude's own transcript folders
// under each home partyline reads sessions from: ~/.claude/projects/<encoded path>, for the
// tree and for every folder inside it a session was started in. Those that exist are kept from
// sessions outside the boundary with the tree itself: they hold what its sessions read and wrote.
func claudeTranscriptFolders(trees []string) []string {
	homes := []string{configHome("claude")}
	for _, root := range loadSessionRoots() {
		if h := filepath.Join(root.Home, ".claude"); h != homes[0] {
			homes = append(homes, h)
		}
	}
	var out []string
	for _, home := range homes {
		entries, _ := os.ReadDir(filepath.Join(home, "projects"))
		for _, e := range entries {
			for _, tree := range trees {
				if enc := claudeProjectDir(tree); e.IsDir() && (e.Name() == enc || strings.HasPrefix(e.Name(), enc+"-")) {
					out = append(out, resolveDir(filepath.Join(home, "projects", e.Name())))
				}
			}
		}
	}
	return out
}
