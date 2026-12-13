package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// What `ptln boundary` prints and asks: ls, check, and the questions of a bare `add`.

func boundaryLs(acts *boundaryActs, asJSON bool, out io.Writer) error {
	set := loadBoundaries()
	if set.broken != nil {
		return set.problem()
	}
	if asJSON {
		return printJSON(out, acts.summary())
	}
	if len(set.groups) == 0 {
		fmt.Fprintln(out, "no boundaries. Declare one with `ptln boundary add <dir> --engines <a,b> --models <pattern,...> --default-model <id>`")
		return nil
	}
	sum := boundarySummaryOf(set.groups, acts.fresh(), nil)
	for i, g := range set.groups {
		fmt.Fprint(out, g.describe())
		fmt.Fprintf(out, "  status         %s\n", statusLine(sum.Boundaries[i]))
		for _, f := range g.Folders {
			if _, err := os.Stat(f.Path); err != nil {
				fmt.Fprintf(out, "  missing        %s is no longer there. A repository that was moved is found again by its marker the next time something is started or checked in it; otherwise remove this with `ptln boundary rm %s`\n", f.Path, f.Path)
			}
		}
	}
	if note := mcpLegacyNote(set.list); note != "" {
		fmt.Fprintln(out, note)
	}
	return nil
}

// problem is the whole account of a boundaries file that cannot be used: what is wrong, what is
// refused meanwhile, and how to restore or clear it.
func (set boundarySet) problem() error {
	msg := set.broken.Error() + ".\n"
	switch {
	case set.unknown && set.missing:
		msg += "The list of the boundaries it declared (" + boundariesListPath() + ") cannot be read either, so every directory is treated as if it may be in a boundary.\n" +
			"Restore " + boundariesPath() + " from a backup; or, to declare that there are no boundaries, delete " + boundariesListPath() + "."
	case set.unknown:
		msg += "No list of the boundaries it declared survives, so every directory is treated as if it may be in a boundary.\n" +
			"Fix the file at the line named, or restore it from a backup; or, to declare that there are no boundaries, delete it."
	default:
		msg += "These were boundaries when it could last be read, and stay refused until it is put right:\n  " + strings.Join(set.paths, "\n  ") + "\n"
		if set.missing {
			msg += "Restore the file from a backup, or clear each path with `ptln boundary rm <path>`."
		} else {
			msg += "Fix the file at the line named, or restore it from a backup."
		}
	}
	return fmt.Errorf("%s", msg)
}

func boundaryCheck(args []string, out io.Writer) error {
	if len(args) > 1 {
		return fmt.Errorf("%s", boundaryUsage)
	}
	dir := "."
	if len(args) == 1 {
		dir = args[0]
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	set := loadBoundaries()
	b, why, err := set.match(abs)
	if b != nil {
		followMoved(set, b)
	}
	switch {
	case err != nil:
		return err
	case set.broken != nil:
		return fmt.Errorf("%w. %s was not in a boundary when it could last be read; `ptln boundary ls` shows what is wrong with it", set.broken, abs)
	case b == nil:
		fmt.Fprintf(out, "%s is not in a boundary.\n", abs)
		if text := boundaryContainsText(abs); text != "" {
			fmt.Fprintln(out, text)
		}
	default:
		fmt.Fprintf(out, "%s is in the boundary %s: %s.\n%s%s%s%s", abs, b.Path, why, b.describe(), boundaryOffList, boundarySessionsList(b), boundaryLimits)
	}
	mcpCheckReport(abs, b, set.list, out)
	readBlockReport(out, abs)
	return nil
}

// boundaryLimits is what `ptln boundary check` says the boundary does not cover.
const boundaryLimits = "Only the model's id is checked, not where it is served from: an engine's own configuration, a project settings file or the environment can point the same id at another endpoint.\n" +
	"Hooks and loop check commands are your own commands: partyline does not inspect what they start.\n"

// boundaryModels is the engine's own model list, asked of the engine. A variable so a test can
// stand in for it.
var boundaryModels = eng.ListModels

// askBoundary is `ptln boundary add <dir>` with no flags: one question per field, each answered
// with a line. An empty line leaves the field empty.
func askBoundary(b boundary, in io.Reader, out io.Writer) (boundary, error) {
	r := bufio.NewReader(in)
	ask := func(question string) (string, error) {
		fmt.Fprint(out, question)
		line, err := r.ReadString('\n')
		if err != nil && line == "" {
			return "", fmt.Errorf("boundary not added: the questions were not all answered")
		}
		return strings.TrimSpace(line), nil
	}
	fmt.Fprintf(out, "Declaring a boundary at %s.\n", b.Path)
	engines, err := ask("Engines that may start here, comma-separated (" + strings.Join(eng.Names(), ", ") + "): ")
	if err != nil {
		return b, err
	}
	b.Engines = splitList(engines)
	for _, e := range b.Engines {
		const show = 40
		models := boundaryModels(e)
		if len(models) == 0 {
			continue // the engine has no list, or could not be asked
		}
		fmt.Fprintf(out, "Models %s lists:\n", e)
		for i, m := range models {
			if i == show {
				fmt.Fprintf(out, "  and %d more\n", len(models)-show)
				break
			}
			fmt.Fprintf(out, "  %s\n", m)
		}
	}
	models, err := ask("Model patterns allowed, comma-separated (the full id; * stands for any run of characters): ")
	if err != nil {
		return b, err
	}
	b.Models = splitList(models)
	if b.DefaultModel, err = ask("Default model, for a session started without --model (enter for none): "); err != nil {
		return b, err
	}
	b.Label, err = ask("Label (enter for none): ")
	return b, err
}
