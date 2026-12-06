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

const usageUsage = "usage: ptln usage [--since <n>d] [--by day|model|session|project|kind|engine|account] [--account <home>] [--engine <name>] [--model <id>] [--project <path>] [--kind <kind>] [--json]\n       ptln usage --web [--no-open]\n       ptln usage prices [--json]"

func usageMain(args []string) {
	if len(args) > 0 && args[0] == "prices" {
		if len(args) > 2 || (len(args) == 2 && args[1] != "--json") {
			fatal(fmt.Errorf("usage: ptln usage prices [--json]"))
		}
		usagePricesPrint(os.Stdout, len(args) == 2)
		return
	}
	q, mode, err := usageArgs(args)
	if err != nil {
		fatal(err)
	}
	if mode.web {
		if err := usageWebMain(os.Stdout, !mode.noOpen); err != nil {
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
type usageMode struct{ json, web, noOpen bool }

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
	if mode.noOpen && !mode.web {
		return q, mode, fmt.Errorf("--no-open goes with --web\n%s", usageUsage)
	}
	return q, mode, nil
}
