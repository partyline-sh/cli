package engine

import (
	"context"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// models.go — ask the engine what it can run, instead of making a person guess.
//
// A model was a free-text field validated only by shape (`modelRe`). A typo passed validation, rode
// all the way to a worker, and failed fifteen minutes later for a reason invisible from the board.
// Several engines can answer the question themselves; the ones that can should be asked.
//
// DELIBERATELY NOT A REGISTRY. We do not ship a list of model names: it would be stale the week it
// was written, wrong for anyone on a custom endpoint, and it would claim knowledge we do not have.
// The engine on the operator's machine, configured with the operator's keys, is the only thing that
// knows what that machine can actually run.
//
// Empty means "we could not ask" — never "there are none". The caller keeps free text either way, so
// discovery is an assist, never a gate.

const modelsTimeout = 12 * time.Second

// ListModels returns the model identifiers this engine reports on THIS machine, newest listing order
// preserved where the engine implies one. nil when the engine has no listing command, is not
// installed, or errors — all of which mean the same thing to a caller: fall back to free text.
func ListModels(engine string) []string { return ListModelsWithin(engine, modelsTimeout) }

// CanListModels reports whether asking is possible here: the engine has a listing command and is
// installed. A caller that will wait on the listing can say so first.
func CanListModels(engine string) bool {
	spec, ok := Lookup(engine)
	if !ok || len(spec.Models) == 0 {
		return false
	}
	_, err := exec.LookPath(spec.Bin)
	return err == nil
}

// ListModelsWithin is ListModels for a caller a person is waiting on: the listing is abandoned
// after limit, and an abandoned listing reads as "could not ask", the same as every other failure.
func ListModelsWithin(engine string, limit time.Duration) []string {
	spec, ok := Lookup(engine)
	if !ok || len(spec.Models) == 0 {
		return nil
	}
	if _, err := exec.LookPath(spec.Bin); err != nil {
		return nil // not installed here — not an error, just nothing to say
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, spec.Bin, spec.Models...)
	// A killed CLI can leave a child holding the output pipe; without this Output waits for it.
	cmd.WaitDelay = 200 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseModels(string(out))
}

// parseModels pulls identifiers out of a listing. Kept forgiving on purpose: every CLI prints this
// differently, the format is not a contract any of them publish, and a parser that demands one shape
// breaks silently the next time a vendor pads a column.
//
// The rule is shallow but not blind: a line counts when it is a model id (IsModelID), optionally
// followed by a parenthesised note. An entry here can be picked and started on, so prose must not
// get through; a format this does not know yields an empty list, which callers treat as "could not
// ask" and fall back to free text.
func parseModels(out string) []string {
	var models []string
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-") || strings.HasPrefix(line, "#") {
			continue
		}
		// Many CLIs print "Provider: model-id". Strip that label — but ONLY when the colon is part
		// of a LEADING word, or "gpt-4o (aliases: 4o)" gets cut at the wrong colon and yields "4o)".
		if i := strings.Index(line, ": "); i > 0 && i < 24 && !strings.Contains(line[:i], " ") {
			line = line[i+2:]
		}
		id := strings.Fields(line)
		// A listing line is a model id alone, or an id and a parenthesised note ("gpt-4o (aliases:
		// 4o)"). Anything else is a banner or a sentence ("Available models", "Fetching…"), and a
		// word that ends in a colon is a heading. Taking their first word offered prose as a model.
		if len(id) == 0 || (len(id) > 1 && !strings.HasPrefix(id[1], "(")) || strings.HasSuffix(id[0], ":") {
			continue
		}
		m := strings.TrimSuffix(id[0], ",")
		if !IsModelID(m) || seen[m] {
			continue
		}
		seen[m] = true
		models = append(models, m)
	}
	sort.Strings(models)
	return models
}
