package main

import (
	"context"
	"os/exec"
)

// headlessClaude is a non-interactive claude run that gets only what partyline gives it. Each flag
// closes a hole found by running claude 2.1.311 on 2026-10-27:
//
//   - --restricted: without it, `claude -p` loads the repository's .claude/settings.json and runs
//     that repository's hooks with no trust prompt. Restricted mode ignores user, project and
//     local settings files, confines the file tools to the working directory (a Read of a file
//     outside it is refused), and refuses bypassPermissions.
//   - --strict-mcp-config: --tools limits only the built-in tools. Every MCP server in the user's
//     settings stayed available, including ones that write (ticket and note creation).
//   - --tools: the complete built-in tool list, "" for none.
//
// prompt "" leaves the prompt off the command line; the caller then sets cmd.Stdin to it. Linux caps
// one argument at 128 KiB (MAX_ARG_STRLEN), which a prompt carrying a diff can exceed. Otherwise
// Stdin stays nil, which exec connects to /dev/null: claude would wait for piped input.
//
// In a data boundary it starts only when the boundary lists claude and the model, like a session,
// and it must name its model: the default model is put only on a session. ctx carries the
// repository dir is a copy of, when it is one (withLaunchSource).
//
// Outside a data boundary it cannot be given the settings that keep a boundary's files from a
// session (it ignores settings), so with any tool it refuses to start in a folder that has a
// boundary below it (restrictedRunBlocked).
func headlessClaude(ctx context.Context, dir, prompt, tools string, args ...string) (*exec.Cmd, error) {
	full := []string{"-p"}
	if prompt != "" {
		full = append(full, prompt)
	}
	full = append(append(full, "--restricted", "--strict-mcp-config", "--tools", tools), args...)
	launch := Spec{Run: "background", Label: "a claude run in " + dir, Argv: append([]string{"claude"}, full...), Dir: dir, Source: launchSourceOf(ctx)}
	if err := boundaryAllowsLaunch(&launch); err != nil {
		return nil, err
	}
	if err := restrictedRunBlocked(launch, tools); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "claude", full...)
	cmd.Dir = dir
	return cmd, nil
}
