package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// The read block for codex: a permissions profile passed on the command line as -c overrides,
// one inline table per -c, in exactly the forms measured on a real codex (section 3 of
// docs/plans/data-boundaries-measurements.md). Nothing is written into the person's config.
//
// Measured on the real run path: a sandbox mode given with -s/--sandbox switches the profile's
// deny rule OFF. So a blocked codex is started with the profile and NO -s; whether it may write,
// and where, is said in the profile itself. Each role gets one measured profile:
//
//	reviewer, arbiter    R   reads everywhere but the protected paths, writes nowhere
//	interactive session  B   also writes its workspace, the temp folders and /tmp; network on
//	builder, own folder  B2  writes its workspace, the loop's folder and the user's temp folder;
//	                         network on; shared /tmp stays closed
//	builder, no folder   B
//
// A codex job is not started at all while a boundary exists: codex inside the job sandbox was
// not measured.

// codexDeny is the deny entries of a profile's filesystem table, one per protected path.
func codexDeny(paths []string) (string, error) {
	var b strings.Builder
	for _, p := range paths {
		if !filepath.IsAbs(p) || strings.ContainsAny(p, "\"\\\n\r\t") {
			return "", fmt.Errorf("the boundary path %q cannot be written as a key of codex's permissions table without escaping, a form that was not measured", p)
		}
		b.WriteString(`,"` + p + `"="deny"`)
	}
	return b.String(), nil
}

// codexProfileR is the read-only profile for paths.
func codexProfileR(paths []string) ([]string, error) {
	deny, err := codexDeny(paths)
	if err != nil {
		return nil, err
	}
	return []string{"-c", `permissions.partyline_boundary_ro.filesystem={":root"="read"` + deny + `}`, "-c", `default_permissions="partyline_boundary_ro"`}, nil
}

// codexProfileB is the write profile for paths, with the network on. With no extra folders it
// is profile B (the temp folders and /tmp writable); with them it is B2: those folders writable
// instead, and shared /tmp closed.
func codexProfileB(paths []string, folders ...string) ([]string, error) {
	deny, err := codexDeny(paths)
	if err != nil {
		return nil, err
	}
	write := `,":tmpdir"="write",":slash_tmp"="write"`
	if len(folders) > 0 {
		write = ""
		for _, f := range folders {
			if strings.ContainsAny(f, "\"\\\n\r\t") || withinAny(f, paths) {
				return nil, fmt.Errorf("the folder %s, which the builder writes in, lies in a boundary or cannot be written into codex's permissions table as it is", f)
			}
			write += `,"` + f + `"="write"`
		}
	}
	return []string{"-c", `permissions.partyline_boundary_rw.filesystem={":root"="read"` + deny + `,":workspace_roots"={"."="write"}` + write + `}`,
		"-c", `permissions.partyline_boundary_rw.network={enabled=true}`, "-c", `default_permissions="partyline_boundary_rw"`}, nil
}

// codexBlockArgv is argv (a codex command) with profile placed last, after everything typed, so
// no earlier override can replace it. own are partyline's own arguments that set a sandbox mode
// or add a directory; they are taken out, because the profile says what they said. Anything
// else in argv that would switch the profile off or replace it refuses the launch.
func codexBlockArgv(goos, home string, argv []string, own [][]string, profile []string) ([]string, error) {
	if goos != "darwin" {
		return nil, fmt.Errorf("the permission profile that keeps a boundary's files from codex was measured on macOS only, so on %s codex is not started outside a boundary while one exists", goos)
	}
	if why := codexConfigDefeat(home); why != "" {
		return nil, fmt.Errorf("%s. Change that file, or remove the boundary", why)
	}
	out := slices.Clone(argv)
	for _, words := range own {
		for i := 1; i+len(words) <= len(out); i++ {
			if slices.Equal(out[i:i+len(words)], words) {
				out = slices.Delete(out, i, i+len(words))
				break
			}
		}
	}
	if word := eng.CodexProfileDefeat(out); word != "" {
		return nil, fmt.Errorf("its command has %s, which would switch off or replace the permission profile that keeps a boundary's files from codex (measured: a sandbox mode given as a flag switches the profile's deny rule off)", word)
	}
	end := slices.Index(out, "--") // nothing after `--` is an option
	if end < 0 {
		end = len(out)
	}
	return slices.Insert(out, end, profile...), nil
}

// codexSessionBlock is the read block for an interactive codex session: profile B, so it keeps
// the network and the temp folders it has today. Partyline's own --add-dir for the chat folder
// is taken out: --add-dir beside a profile was not measured. home is the session's account home
// ("" for the person's own).
func codexSessionBlock(goos, home string, argv, paths []string) ([]string, error) {
	profile, err := codexProfileB(paths)
	if err != nil {
		return nil, err
	}
	return codexBlockArgv(goos, home, argv, [][]string{{"--add-dir", chatDir()}}, profile)
}

// codexRoleBlock is args (codex's arguments, without the program) for a reviewer or a builder
// that works outside a boundary: unchanged when nothing is kept from it, else with the role's
// profile in place of partyline's own sandbox arguments. sp says where it works.
func codexRoleBlock(sp Spec, args []string, own [][]string, profile func(paths []string) ([]string, error)) ([]string, error) {
	refuse := func(err error) ([]string, error) {
		return nil, &boundaryRefusal{what: sp.Label, rule: err.Error(), show: readBlockShow}
	}
	paths, err := sessionProtectedPaths(sp)
	if err != nil {
		return refuse(err)
	}
	if len(paths) == 0 {
		return args, nil
	}
	p, err := profile(paths)
	if err != nil {
		return refuse(err)
	}
	argv, err := codexBlockArgv(readBlockOS, sp.AccountHome, append([]string{"codex"}, args...), own, p)
	if err != nil {
		return refuse(err)
	}
	return argv[1:], nil
}

// codexReviewBlock is the reviewer's and the arbiter's arguments: the read-only profile in place
// of `-s read-only`.
func codexReviewBlock(sp Spec, args []string) ([]string, error) {
	return codexRoleBlock(sp, args, [][]string{{"-s", "read-only"}}, codexProfileR)
}

// codexBuildBlock is the builder's arguments: profile B2 when the loop owns a scratch folder
// (its TMPDIR; macOS mktemp ignores TMPDIR, so the user's own temp folder is writable too),
// profile B when it does not. No -s, none of the sandbox_workspace_write overrides and no
// --add-dir: the profile says all of it.
func codexBuildBlock(sp Spec, args []string, scratch string) ([]string, error) {
	own := [][]string{{"-s", "workspace-write"}, {"-c", "sandbox_workspace_write.network_access=true"},
		{"-c", "sandbox_workspace_write.exclude_slash_tmp=true"}, {"--add-dir", filepath.Clean(os.TempDir())}}
	return codexRoleBlock(sp, args, own, func(paths []string) ([]string, error) {
		if scratch == "" {
			return codexProfileB(paths)
		}
		var folders []string
		for _, f := range []string{scratch, os.TempDir()} {
			real, err := filepath.EvalSymlinks(f)
			if err != nil {
				return nil, fmt.Errorf("the folder %s, which the builder writes in, cannot be resolved (%v)", f, err)
			}
			folders = append(folders, real)
		}
		return codexProfileB(paths, folders...)
	})
}

// codexJobRefused refuses a codex job while a boundary exists: a job runs codex inside the job
// sandbox (or with its sandbox off), and neither was measured with the profile.
func codexJobRefused(engine, id string) error {
	if engine != "codex" || !boundariesDeclared() {
		return nil
	}
	return &boundaryRefusal{what: "job " + id, rule: "a codex job is not started while a data boundary exists: codex inside the job sandbox was not measured with the permission profile that keeps a boundary's files from it",
		show: "`ptln boundary ls` lists the boundaries"}
}
