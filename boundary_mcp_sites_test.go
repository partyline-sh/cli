package main

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	eng "partyline.sh/partyline/internal/engine"
)

// mcpLimitExempt are the engine launch units that do not call withMCPLimit themselves, with why.
// A launch unit is a function that asks the boundary (boundaryAllowsLaunch) or starts an engine
// binary by name (exec.Command "claude", "codex", …).
var mcpLimitExempt = map[string]string{
	"checkRepo":              "approval preflight for a local checkout; no engine is started",
	"bootstrapClusterLoop":   "checks the local worktree, then starts the existing batch review and builder paths, which apply their MCP limits",
	"panelEngine":            "the pane's wrapper: it re-asks the boundary on an argv the spawner (tmuxMergeIdentity, reattach) already held to the limit",
	"headlessClaude":         "starts claude with --strict-mcp-config and no --mcp-config: no MCP server at all (checked below)",
	"builderClaudeCmd":       "builds the command only; runBuilder holds it to the limit before it starts",
	"llmSessions":            "runs `llm logs list`, which reads a log and starts no model",
	"startPinned":            "the job precheck runs before jobsEngineArgs builds and restricts its engine argv",
	"jobsSuperviseMain":      "jobsEngineArgs already restricted the persisted engine argv",
	"clusterIsolateLinux":    "the host supervisor launches the job container with the argv restricted by jobsEngineArgs",
	"clusterRunModelAdapter": "the container entrypoint passes jobsEngineArgs' restricted argv to Codex",
	"clusterEngineEligible":  "precheck only: it filters the worker's offers without starting a model",
	"jobsVerifyBrowser":      "runs the approved browser check script without a model or MCP configuration",
	"contractorMain":         "starts ptln's own contractor command, not an engine: the engine it starts (runBuilder, runCodexReviewer) is held to the limit there",
	"arbitrate":              "precheck only: the arbiter runs through runReviewer (runCodexReviewer, or runClaudeReviewer's headlessClaude)",
	"decideRuling":           "precheck only: the decider runs through runReviewer",
	"runClaudeReviewer":      "starts claude through headlessClaude: no MCP server at all",
	"backlogOpenTab":         "precheck only: the session is started by tmuxMerge (tmuxMergeIdentity)",
	"llmsNew":                "precheck only: the session is started by tmuxMerge (tmuxMergeIdentity)",
	"menuDispatchStart":      "precheck only: the session is started by tmuxMerge (tmuxMergeIdentity)",
	"newSessionFlow":         "precheck only: the session is started by tmuxMerge (tmuxMergeIdentity)",
	"openInNewTab":           "precheck only: the new tab runs `ptln llms resume`, whose resumeSession holds it to the limit",
	"refusedWorkspaceSpecs":  "precheck only: the restored sessions are started by tmuxMerge (tmuxMergeIdentity)",
}

// Every engine launch Partyline makes is held to the MCP limit, or is listed above with why.
func TestEveryEngineLaunchIsHeldToTheMCPLimit(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	var units []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			asks, starts, limits := false, false, false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name := ""
				switch fun := c.Fun.(type) {
				case *ast.Ident:
					name = fun.Name
				case *ast.SelectorExpr:
					name = fun.Sel.Name
				}
				switch name {
				case "boundaryAllowsLaunch":
					asks = true
				case "withMCPLimit":
					limits = true
				case "Command", "CommandContext":
					for _, a := range c.Args {
						if lit, ok := a.(*ast.BasicLit); ok && lit.Kind == token.STRING {
							if s, _ := strconv.Unquote(lit.Value); slices.Contains(eng.Names(), s) {
								starts = true
							}
						}
					}
				}
				return true
			})
			if (asks || starts) && !limits {
				units = append(units, fn.Name.Name)
			}
		}
	}
	sort.Strings(units)
	for _, u := range units {
		if mcpLimitExempt[u] == "" {
			t.Errorf("%s starts an engine or asks the boundary about one and does not call withMCPLimit: hold its argv to the limit, or add it to mcpLimitExempt with why", u)
		}
	}
	cmd, err := headlessClaude(context.Background(), t.TempDir(), "", "")
	if err != nil || !slices.Contains(cmd.Args, "--strict-mcp-config") || slices.Contains(cmd.Args, "--mcp-config") {
		t.Errorf("headlessClaude no longer starts claude with no MCP server: %q %v", cmd.Args, err)
	}
	for u := range mcpLimitExempt {
		if !slices.Contains(units, u) {
			t.Errorf("mcpLimitExempt lists %s, which is not an unlimited launch unit any more: remove it", u)
		}
	}
}
