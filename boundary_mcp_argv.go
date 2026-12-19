package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// Holding one launch to its MCP limit, per engine. withMCPLimit is called right after the read
// block (withReadBlock, codexBuildBlock) at every place that gives one: every start of a session
// and every run that loads the person's MCP configuration (TestEveryReadBlockSiteLimitsMCP).
// After, because the read block refuses a codex command that switches a feature, and the limit
// switches two off. With no boundary declared it reads nothing and changes nothing.
//
//   - claude: --strict-mcp-config, which makes claude use only the servers given with
//     --mcp-config (not the user, local or project scopes, not plugins' servers, not claude.ai
//     connectors: read from claude 2.1.341's own messages), and --mcp-config naming a file that
//     holds exactly the servers it may have, resolved from the person's configuration. The file
//     is the person's definitions, which can carry tokens, so it is never put on the command
//     line: it is written 0600 in Partyline's own folder (boundary_mcp_files.go). Partyline's
//     own server is added to the same flag in the pane (panelEngineArgs).
//   - codex: each server it may not have is switched off with -c mcp_servers.<name>.enabled=false,
//     placed after everything typed so nothing typed outranks it (a later -c wins, and one after
//     a subcommand outranks one before it: codex-rs utils/cli/src/config_override.rs,
//     config/src/overrides.rs), with a stand-in for how it is
//     reached (a server codex would not otherwise load, an untrusted project's, must still be a
//     valid definition, or codex refuses its whole configuration). Inside a boundary its plugins
//     and ChatGPT apps, which bring servers of their own, are switched off too.
//   - opencode: Partyline has no way to hold one opencode session to a list (its servers live in
//     a background service shared by every session). It is started only while it has no server
//     the limit would take away.
//   - any other engine: Partyline does not read its MCP configuration. It is not started inside a
//     boundary, and is started unchanged outside one.

// withMCPLimit is argv held to sp's MCP limit, and the limit's tag for the pane.
func withMCPLimit(sp Spec, argv []string) (out []string, tag string, err error) {
	what := specName(sp)
	if sp.Run != "" {
		what = sp.Label
	}
	refuse := func(rule string) ([]string, string, error) {
		return nil, "", &boundaryRefusal{what: what, rule: rule, show: "`ptln boundary check` shows which MCP servers each boundary allows"}
	}
	l, err := mcpLimitFor(sp, argv)
	if err != nil {
		return refuse(err.Error())
	}
	if !hasGeneratedMCPConfig(argv) && !l.inside && len(l.withheld) == 0 && (!l.member || (len(l.claims) == 0 && boundaryMCPEnforced(mcpEngineOf(argv[0])))) {
		return argv, "", nil
	}
	if note := mcpLegacyNote(l.in); note != "" { // a boundary declared before its list existed
		fmt.Fprintln(os.Stderr, "ptln:", note)
		postNotice(note)
	}
	program := filepath.Base(argv[0])
	name := program
	if e, known := eng.ForProgram(program); known {
		name = e.Name
	}
	switch name {
	case "claude":
		dirs, _ := launchDirs(Spec{Dir: sp.Dir, Source: sp.Source, Argv: argv})
		dir := sp.Dir
		if len(dirs) > 0 {
			dir = dirs[0]
		}
		var why string
		if why, err = claudeAgentRefusal(l, dir, sp.AccountHome, argv); err == nil && why != "" {
			err = fmt.Errorf("%s. Remove it from the agent, or allow the server", why)
		}
		if err == nil {
			out, err = claudeMCPArgv(l, argv)
		}
	case "codex":
		out, err = codexMCPArgv(l, argv)
	case "opencode":
		var extra []string
		for _, s := range l.servers {
			if !l.mayUseServer(s) && !slices.Contains(extra, s.name) {
				extra = append(extra, s.name)
			}
		}
		switch {
		case len(extra) > 0 && l.inside:
			err = fmt.Errorf("opencode would have the MCP servers %s, %s, and Partyline cannot hold an opencode session to a list (its servers run in a background service every opencode session shares). Remove them from opencode's configuration, or allow them", strings.Join(extra, ", "), l.allowedText())
		case len(extra) > 0:
			err = fmt.Errorf("opencode would have the MCP servers %s, which a data boundary claims, and Partyline cannot withhold a server from one opencode session (its servers run in a background service every opencode session shares)", strings.Join(extra, ", "))
		default:
			out = argv
		}
	default:
		if !l.inside && !l.member {
			return argv, "", nil
		}
		err = fmt.Errorf("Partyline reads no MCP configuration of %s and cannot restrict its MCP servers inside a boundary", name)
		if l.inside {
			err = fmt.Errorf("%v, and %s", err, l.allowedText())
		}
	}
	if err != nil {
		return refuse(err.Error())
	}
	return out, l.tag(), nil
}

// optionEnd is where options may still be added to argv: before `--`, after which every word is
// an argument.
func optionEnd(argv []string) int {
	if i := slices.Index(argv, "--"); i >= 0 {
		return i
	}
	return len(argv)
}

// claudeMCPArgv is a claude command held to l.
func claudeMCPArgv(l mcpLimit, argv []string) ([]string, error) {
	if claudeManagedMCPPresent() {
		return nil, fmt.Errorf("an MCP configuration your organization manages is in place (%s), and while it is claude refuses --strict-mcp-config, which is how Partyline holds a claude session to a list", claudeManagedMCP())
	}
	// Generated definitions are a previous policy's output, never policy input.
	// Remove them and rebuild solely from the current effective configuration.
	clean := make([]string, 0, len(argv))
	end := optionEnd(argv)
	for i := 0; i < end; i++ {
		a := argv[i]
		if a == "--mcp-config" || strings.HasPrefix(a, "--mcp-config=") {
			path := strings.TrimPrefix(a, "--mcp-config=")
			if a == "--mcp-config" && i+1 < end {
				i++
				path = argv[i]
			}
			if mcpConfigOurs(path) {
				continue
			}
			return nil, fmt.Errorf("its command names MCP servers of its own with --mcp-config, which Partyline cannot hold to the boundaries' lists")
		}
		clean = append(clean, a)
	}
	argv = append(clean, argv[end:]...)
	end = optionEnd(argv)
	keep := map[string]json.RawMessage{}
	for _, s := range l.effective() {
		switch {
		case s.name == partylineMCP && !isPartylineOwn(s):
			// The pane gives Partyline's own server this name; the person's is left out.
			mcpWarn(fmt.Sprintf("the MCP server named %s in %s is not Partyline's own, and a session held to a data boundary's MCP limit does not get it: rename it to use it", partylineMCP, s.from))
		case s.name == partylineMCP:
		case l.mayUseServer(s):
			keep[s.name] = s.def
		}
	}
	add := []string{}
	if !slices.Contains(argv[:end], "--strict-mcp-config") {
		add = append(add, "--strict-mcp-config")
	}
	if len(keep) > 0 {
		path, err := writeMCPConfig(keep)
		if err != nil {
			return nil, fmt.Errorf("the file holding the MCP servers it may use could not be written (%v)", err)
		}
		add = append(add, "--mcp-config", path)
	}
	return slices.Insert(slices.Clone(argv), end, add...), nil
}

// codexMCPArgv is a codex command held to l.
func codexMCPArgv(l mcpLimit, argv []string) ([]string, error) {
	if f := codexManagedPresent(); f != "" {
		return nil, fmt.Errorf("codex takes configuration your organization manages from %s, which Partyline cannot read, so which MCP servers it would have is unknown", f)
	}
	end := optionEnd(argv)
	typed := map[string]bool{}
	for i := 1; i < end; i++ {
		a, value := argv[i], ""
		switch {
		case (a == "-c" || a == "--config") && i+1 < end:
			value, i = argv[i+1], i+1
		case strings.HasPrefix(a, "-c") && len(a) > 2 && !strings.HasPrefix(a, "--"):
			value = strings.TrimPrefix(a[2:], "=") // -cKEY=VALUE, the short flag with its value attached
		case strings.HasPrefix(a, "--config="):
			value = strings.TrimPrefix(a, "--config=")
		case a == "--enable" && i+1 < end:
			value, i = "features."+argv[i+1]+"=true", i+1
		case strings.HasPrefix(a, "--enable="):
			value = "features." + strings.TrimPrefix(a, "--enable=") + "=true"
		default:
			continue
		}
		key, _, _ := strings.Cut(value, "=")
		key = strings.TrimSpace(key)
		switch {
		case l.inside && (key == "features" || key == "features.plugins" || key == "features.apps"):
			// --enable is folded in after every -c at its level (codex-rs cli/src/main.rs), so
			// one typed would outrank the switch below.
			return nil, fmt.Errorf("its command sets codex's plugins or apps (%s), which bring MCP servers Partyline cannot hold to the boundary's list", value)
		case key == "mcp_servers":
			return nil, fmt.Errorf("its command replaces codex's whole MCP server table (-c %s=…), which Partyline cannot hold to the boundaries' lists", key)
		case strings.HasPrefix(key, "mcp_servers."):
			name, _, _ := strings.Cut(strings.TrimPrefix(key, "mcp_servers."), ".")
			if l.member && len(l.claims) > 0 && !codexMCPDisable(value) {
				return nil, fmt.Errorf("its command defines MCP servers (%s), whose identities Partyline cannot check against other boundaries' claims", key)
			}
			typed[name] = true
		}
	}
	kind, own := map[string]string{}, map[string]bool{}
	var names []string
	for _, s := range l.servers {
		if _, seen := kind[s.name]; !seen {
			kind[s.name], own[s.name] = "command", isPartylineOwn(s)
			if s.command == "" && s.url != "" {
				kind[s.name] = "url"
			}
			names = append(names, s.name)
		}
		if s.scope == "managed" && !l.mayUseServer(s) {
			return nil, fmt.Errorf("the MCP server %s is defined in %s, which outranks every flag Partyline can give codex, so it cannot be switched off for this session", s.name, s.from)
		}
	}
	for name := range typed {
		if _, seen := kind[name]; !seen {
			kind[name], names = "command", append(names, name)
		}
	}
	slices.Sort(names)
	var add []string
	for _, name := range names {
		if own[name] || l.mayUse(name) {
			continue
		}
		if name == partylineMCP {
			// Partyline's own server is given to codex under this name in the pane (-c
			// mcp_servers.partyline.*), so switching the person's off would switch it off too.
			return nil, fmt.Errorf("codex's configuration has an MCP server named %s that is not Partyline's own; Partyline's own is given that name, so the person's cannot be switched off alone. Rename it", partylineMCP)
		}
		if strings.Contains(name, ".") {
			return nil, fmt.Errorf("the MCP server %q has a dot in its name, and codex's -c cannot name it to switch it off", name)
		}
		stand := `"ptln-withheld"`
		if kind[name] == "url" {
			stand = `"http://127.0.0.1:9/ptln-withheld"`
		}
		add = append(add, "-c", "mcp_servers."+name+"."+kind[name]+"="+stand, "-c", "mcp_servers."+name+".enabled=false")
	}
	if l.inside {
		add = append(add, "-c", "features.plugins=false", "-c", "features.apps=false")
	}
	return slices.Insert(slices.Clone(argv), end, add...), nil
}

// mergeOwnMCP is argv with own (Partyline's own server, as JSON) added to the --mcp-config
// Partyline wrote, when there is one: claude takes several values after one --mcp-config, so
// the flag is not given twice.
func mergeOwnMCP(argv []string, own string) ([]string, bool) {
	for i := 1; i+1 < optionEnd(argv); i++ {
		if argv[i] == "--mcp-config" && mcpConfigOurs(argv[i+1]) {
			return slices.Insert(slices.Clone(argv), i+2, own), true
		}
	}
	return argv, false
}

// mcpWarn says something about a launch's MCP servers on stderr and as a notice, once per text
// (postNotice does not queue the same text twice).
func mcpWarn(text string) {
	fmt.Fprintln(os.Stderr, "ptln: warning:", text)
	postNotice(text)
}

// boundaryMCPEnforced names the engines handled by withMCPLimit.
// TestBoundaryMCPDispatchCoverage ties this declaration to the dispatch.
func boundaryMCPEnforced(name string) bool {
	switch name {
	case "claude", "codex", "opencode":
		return true
	}
	return false
}

// A per-server enabled=false override cannot introduce or redirect an egress path.
// Other overrides still require identity checks when a not-limited member has claims.
func codexMCPDisable(value string) bool {
	key, raw, ok := strings.Cut(value, "=")
	key = strings.TrimSpace(key)
	name := strings.TrimSuffix(strings.TrimPrefix(key, "mcp_servers."), ".enabled")
	return ok && strings.HasPrefix(key, "mcp_servers.") && strings.HasSuffix(key, ".enabled") &&
		name != "" && !strings.ContainsAny(name, ".\"' ") && strings.TrimSpace(raw) == "false"
}

func hasGeneratedMCPConfig(argv []string) bool {
	end := optionEnd(argv)
	for i, a := range argv[:end] {
		if a == "--mcp-config" && i+1 < end && mcpConfigOurs(argv[i+1]) ||
			strings.HasPrefix(a, "--mcp-config=") && mcpConfigOurs(strings.TrimPrefix(a, "--mcp-config=")) {
			return true
		}
	}
	return false
}
