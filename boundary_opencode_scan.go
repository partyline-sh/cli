package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Every model an interactive opencode session could be put on from its configuration.
//
// The starting model is the top-level "model" of the nearest opencode.json (measured, see
// docs/plans/data-boundaries-measurements.md). But a session is not held to it: an agent or a
// mode chosen inside the screen brings its own model (agent.<name>.model, mode.<name>.model, an
// agent file's front matter), small_model serves the lighter requests, and opencode merges the
// configuration of every folder above the start folder and of its global folder. So in a boundary
// every model named in any file opencode may read must be one the boundary allows, a file that
// cannot be read as written is refused, and a file that defines a provider used by an allowed
// model is refused: the id is all a boundary checks, and where it is served from would then be
// that file's to say.

// opencodeNamed is one value found in one file: a model, or a provider's id.
type opencodeNamed struct{ file, where, value string }

// opencodeConfigDirs is, per folder, the files opencode may read there: the project form (in the
// start folder and each folder above it) and the global form.
var opencodeProjectFiles = []string{"opencode.json", "opencode.jsonc", filepath.Join(".opencode", "opencode.json"), filepath.Join(".opencode", "opencode.jsonc")}
var opencodeGlobalFiles = []string{"opencode.json", "opencode.jsonc", "config.json"}
var opencodeAgentDirs = []string{"agent", "agents", "mode", "modes", "command", "commands"}

// opencodeGlobalDir is opencode's global configuration folder.
func opencodeGlobalDir() string {
	if base := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(base) {
		return filepath.Join(base, "opencode")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "opencode")
}

// opencodeNamedIn reads every configuration file opencode may read for a session started in
// start, and returns the models and the provider ids they name. An error names the file that
// cannot be read as written.
func opencodeNamedIn(start string) (models, providers []opencodeNamed, err error) {
	var files, notes []string
	for _, dir := range ancestors(resolveDir(start)) {
		for _, name := range opencodeProjectFiles {
			files = append(files, filepath.Join(dir, name))
		}
		for _, sub := range opencodeAgentDirs {
			found, _ := filepath.Glob(filepath.Join(dir, ".opencode", sub, "*.md"))
			notes = append(notes, found...)
		}
	}
	global := opencodeGlobalDir()
	for _, name := range opencodeGlobalFiles {
		files = append(files, filepath.Join(global, name))
	}
	for _, sub := range opencodeAgentDirs {
		found, _ := filepath.Glob(filepath.Join(global, sub, "*.md"))
		notes = append(notes, found...)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if os.IsNotExist(err) {
			continue
		}
		var config any
		if err != nil {
			return nil, nil, fmt.Errorf("%s cannot be read (%v)", file, err)
		}
		if err := json.Unmarshal(data, &config); err != nil {
			return nil, nil, fmt.Errorf("%s cannot be read as JSON (%v)", file, err)
		}
		found, err := opencodeWalk(file, "", config)
		if err != nil {
			return nil, nil, err
		}
		models = append(models, found...)
		if top, ok := config.(map[string]any); ok {
			if defined, ok := top["provider"].(map[string]any); ok {
				for id := range defined {
					providers = append(providers, opencodeNamed{file, "provider." + id, id})
				}
			}
		}
	}
	for _, file := range notes {
		model, err := frontMatterModel(file)
		if err != nil {
			return nil, nil, err
		}
		if model != "" {
			models = append(models, opencodeNamed{file, "model", model})
		}
	}
	sort.SliceStable(providers, func(i, j int) bool { return providers[i].value < providers[j].value })
	return models, providers, nil
}

// opencodeWalk finds every "model" and "small_model" in a decoded configuration, at any depth.
func opencodeWalk(file, at string, v any) ([]opencodeNamed, error) {
	var out []opencodeNamed
	switch v := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			where := strings.TrimPrefix(at+"."+k, ".")
			if k == "model" || k == "small_model" {
				id, ok := v[k].(string)
				if !ok || id == "" {
					return nil, fmt.Errorf("%s names a model at %s in a form partyline cannot read", file, where)
				}
				out = append(out, opencodeNamed{file, where, id})
				continue
			}
			found, err := opencodeWalk(file, where, v[k])
			if err != nil {
				return nil, err
			}
			out = append(out, found...)
		}
	case []any:
		for i, item := range v {
			found, err := opencodeWalk(file, fmt.Sprintf("%s[%d]", at, i), item)
			if err != nil {
				return nil, err
			}
			out = append(out, found...)
		}
	}
	return out, nil
}

// frontMatterModel is the model an agent, mode or command file names in its front matter, "" for
// none. A front matter that is opened and never closed cannot be read as written.
func frontMatterModel(file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("%s cannot be read (%v)", file, err)
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return "", nil
	}
	model := ""
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			return model, nil
		}
		if key, value, ok := strings.Cut(line, ":"); ok && (strings.TrimSpace(key) == "model" || strings.TrimSpace(key) == "small_model") {
			if model = strings.Trim(strings.TrimSpace(value), `"'`); model == "" {
				return "", fmt.Errorf("%s names a model in its front matter in a form partyline cannot read", file)
			}
		}
	}
	return "", fmt.Errorf("%s has a front matter that is never closed", file)
}

// opencodeConfigRule is why the configuration opencode may read refuses a session started in
// start in the boundary b, or "".
func opencodeConfigRule(b *boundary, start string) string {
	models, providers, err := opencodeNamedIn(start)
	if err != nil {
		return "opencode may read a configuration file that cannot be read as written: " + err.Error()
	}
	served := map[string]string{} // provider id → an allowed model it serves
	for _, m := range models {
		if !b.allowsModel(m.value) {
			return fmt.Sprintf("%s names the model %s (%s), which matches none of the boundary's models, and an agent, a mode or a lighter request inside the session can use it", m.file, m.value, m.where)
		}
		if id, _, ok := strings.Cut(m.value, "/"); ok {
			served[id] = m.value
		}
	}
	for _, p := range providers {
		if model, used := served[p.value]; used {
			return fmt.Sprintf("%s defines the provider %s (%s), which serves the allowed model %s: where that id is served from is then that file's to say, and a boundary cannot yet list a provider definition as acceptable", p.file, p.value, p.where, model)
		}
	}
	return ""
}
