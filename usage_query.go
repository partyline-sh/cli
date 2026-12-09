package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What a usage report is asked for: the same settings on the command line and in the page's API.

type usageQuery struct {
	Days    int    // how many local days, today included
	By      string // one of usageBys
	Summary bool   // no --by given: the days and the top models
	// Filters: a row counts only when it matches each one that is set, by the name a row of that
	// dimension is shown under.
	Account, Engine, Model, Project, Kind string
	Now                                   time.Time
}

// usageBys is what a row can be.
var usageBys = []string{"day", "model", "session", "project", "kind", "engine", "account"}

// usageNow is the clock a report is cut with.
var usageNow = time.Now

// newUsageQuery is the query with nothing asked for: the last seven days, by day, with the top models.
func newUsageQuery() usageQuery { return usageQuery{Days: 7, By: "day", Summary: true} }

// set applies one named setting, as `--name value` on the command line and as name=value in the
// page's API.
func (q *usageQuery) set(name, value string) error {
	switch name {
	case "since":
		n, err := strconv.Atoi(strings.TrimSuffix(value, "d"))
		if err != nil || n < 1 || n > 3660 || !strings.HasSuffix(value, "d") {
			return errors.New("since takes a number of days, like 7d")
		}
		q.Days = n
	case "by":
		if !slices.Contains(usageBys, value) {
			return errors.New("by takes " + strings.Join(usageBys, ", "))
		}
		q.By, q.Summary = value, false
	case "account":
		q.Account = value
	case "engine":
		q.Engine = value
	case "model":
		q.Model = value
	case "project":
		q.Project = value
	case "kind":
		q.Kind = value
	default:
		return fmt.Errorf("unknown setting %q", name)
	}
	return nil
}

// usageSettings are the names set accepts.
var usageSettings = []string{"since", "by", "account", "engine", "model", "project", "kind"}
