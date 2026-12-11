package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// The other ways an engine's command line can choose a model, or where it is served from.
//
// Each entry below was written from that CLI's own --help. A flag listed here is never
// interpreted: it is reported, so a caller that must know the model can refuse.
//
// NOT covered by any entry, because none of it is on the command line:
//   - the engine's own configuration files (~/.claude/settings.json and a project's .claude/,
//     ~/.codex/config.toml, opencode.json, ~/.gemini/settings.json), unless a flag points at one;
//   - the environment of the pane the engine runs in (ANTHROPIC_MODEL, GOOSE_MODEL, a base URL);
//   - agent, plugin and extension definitions on disk, which can pin a model; the flags that
//     select one by name (--agent) are reported, what the definition says is not read;
//   - a model changed inside the session (/model).

func elsewhere(spec Spec, dir, flag, value string) string {
	if spec.ModelElsewhere == nil {
		return ""
	}
	return spec.ModelElsewhere(dir, flag, value)
}

// flagValue splits `--flag=value`; a bare `--flag` keeps the next word as its value.
func flagValue(flag, next string) (name, value string) {
	if n, v, joined := strings.Cut(flag, "="); joined && strings.HasPrefix(n, "--") {
		return n, v
	}
	return flag, next
}

// codexFlag reads one word of a codex command as a flag and its value. clap also takes a short
// flag's value attached (-cmodel=x, -pwork, -sread-only); that is clap's general behaviour, not
// something the help states.
func codexFlag(flag, next string) (name, value string) {
	name, value = flagValue(flag, next)
	if len(flag) > 2 && !strings.HasPrefix(flag, "--") {
		switch flag[:2] {
		case "-c":
			name, value = "-c", strings.TrimPrefix(flag[2:], "=")
		case "-p", "-s":
			name = flag[:2]
		}
	}
	return name, value
}

// codexModelElsewhere: `codex --help` lists -c/--config <key=value>, -p/--profile, --oss,
// --local-provider and --remote.
func codexModelElsewhere(_, flag, next string) string {
	name, value := codexFlag(flag, next)
	switch name {
	case "-c", "--config":
		key, _, _ := strings.Cut(value, "=")
		key = strings.TrimSpace(key)
		if key == "model" || key == "model_provider" || strings.HasPrefix(key, "model_providers.") || key == "profile" || strings.HasPrefix(key, "profiles.") || key == "oss_provider" {
			return "config override " + key
		}
		// Where the model is served from: openai_base_url, chatgpt_base_url, and a base URL or
		// provider put into the environment codex gives its tools and itself.
		if k := strings.ToLower(key); strings.Contains(k, "base_url") || strings.Contains(k, "api_base") || strings.Contains(k, "provider") {
			return "config override " + key
		}
	case "-p", "--profile", "--oss", "--local-provider", "--remote":
		return name
	}
	return ""
}

// claudeModelElsewhere: `claude --help` lists --fallback-model (a second model the session may
// run on), --agent and --agents (an agent can name its own model) and --settings, a JSON string
// or file. In settings, "model" chooses the model and "env" sets variables for the session; the
// help names no variables, so any whose name says it picks a model or an endpoint is reported.
func claudeModelElsewhere(dir, flag, next string) string {
	name, value := flagValue(flag, next)
	switch name {
	case "--fallback-model", "--agent", "--agents":
		return name
	case "--settings":
		doc := []byte(value)
		if !strings.HasPrefix(strings.TrimSpace(value), "{") {
			path := value
			if dir != "" && !filepath.IsAbs(path) {
				path = filepath.Join(dir, path) // claude reads it from the session's folder
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return "--settings file that cannot be read: " + path
			}
			doc = b
		}
		var settings struct {
			Model json.RawMessage            `json:"model"`
			Env   map[string]json.RawMessage `json:"env"`
		}
		if json.Unmarshal(doc, &settings) != nil {
			return "--settings that cannot be parsed"
		}
		if settings.Model != nil {
			return "--settings with a model"
		}
		for key := range settings.Env {
			if k := strings.ToUpper(key); strings.Contains(k, "MODEL") || strings.Contains(k, "BASE_URL") || strings.HasPrefix(k, "CLAUDE_CODE_USE_") {
				return "--settings that sets " + key
			}
		}
	}
	return ""
}

// opencodeModelElsewhere: `opencode --help` lists --agent; an agent can name its own model. It
// also lists --server ("Connect to a server URL instead of the background service", 2.4.4):
// the session is then served by whatever answers at that address.
func opencodeModelElsewhere(_, flag, next string) string {
	if name, _ := flagValue(flag, next); name == "--agent" || name == "--server" {
		return name
	}
	return ""
}

// geminiModelElsewhere: `gemini --help` lists nothing besides -m/--model that chooses a model.
func geminiModelElsewhere(_, _, _ string) string { return "" }

// antigravityModelElsewhere: `agy --help` lists --agent ("Agent for the current CLI session").
func antigravityModelElsewhere(_, flag, next string) string {
	if name, _ := flagValue(flag, next); name == "--agent" {
		return name
	}
	return ""
}

// primeAgentModelElsewhere: `prime-agent --help` lists --provider and --models (a set to cycle).
func primeAgentModelElsewhere(_, flag, next string) string {
	if name, _ := flagValue(flag, next); name == "--provider" || name == "--models" {
		return name
	}
	return ""
}
