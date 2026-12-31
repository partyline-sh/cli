package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

// `ptln usage`: tokens per day, model, session and project, read from the engines' own history
// files through the index in ~/.partyline/usage. Nothing is sent anywhere.

const usageUsage = "usage: ptln usage [--since <n>d] [--by day|model|session|project|kind|engine|account] [--account <home>] [--engine <name>] [--model <id>] [--project <path>] [--kind <kind>] [--json]\n       ptln usage --web [--no-open] [--board]"

func usageMain(args []string) {
	q, mode, err := usageArgs(args)
	if err != nil {
		fatal(err)
	}
	if mode.web {
		if err := usageWebMain(os.Stdout, !mode.noOpen, mode.board); err != nil {
			fatal(err)
		}
		return
	}
	q.Now = usageNow()
	rep, err := usageBuildReport(q)
	if err != nil {
		fatal(err)
	}
	if mode.json {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return
	}
	usagePrint(os.Stdout, rep)
}

// usageMode is how the report is delivered.
type usageMode struct{ json, web, noOpen, board bool }

func usageArgs(args []string) (q usageQuery, mode usageMode, err error) {
	q = newUsageQuery()
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		switch name {
		case "--json":
			mode.json = true
			continue
		case "--web":
			mode.web = true
			continue
		case "--no-open":
			mode.noOpen = true
			continue
		case "--board":
			mode.board = true
			continue
		}
		setting := strings.TrimPrefix(name, "--")
		if !strings.HasPrefix(name, "--") || !slices.Contains(usageSettings, setting) {
			return q, mode, fmt.Errorf("unknown argument %q\n%s", args[i], usageUsage)
		}
		if !joined {
			if i+1 >= len(args) {
				return q, mode, fmt.Errorf("%s needs a value\n%s", name, usageUsage)
			}
			i++
			value = args[i]
		}
		if err := q.set(setting, value); err != nil {
			return q, mode, fmt.Errorf("--%v\n%s", err, usageUsage)
		}
	}
	if (mode.noOpen || mode.board) && !mode.web {
		return q, mode, fmt.Errorf("--no-open and --board go with --web\n%s", usageUsage)
	}
	return q, mode, nil
}
