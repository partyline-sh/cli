package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"partyline.sh/partyline/internal/jobs"
)

// usageJobModelUnknown is the model of a job row whose run did not report one and whose launch
// arguments name none.
const usageJobModelUnknown = "model not recorded"

// usageAdvanceJobs reads every job run that may still change. A run's tokens are the four classes
// its activity summary holds (jobs.TokenUsage). A summary written before job runs recorded the
// classes has input and output only, which are counted as they are; a finished run with no tokens
// in its summary gets a row that says so.
func usageAdvanceJobs(ix *usageIndex) []usageRow {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	records, _ := filepath.Glob(filepath.Join(home, ".partyline", "jobs", "runs", "*", "*", "run.json"))
	var added []usageRow
	for _, record := range records {
		dir := filepath.Dir(record)
		key := "job:" + filepath.Join(filepath.Base(filepath.Dir(dir)), filepath.Base(dir))
		if src := ix.Sources[key]; src != nil && src.Final {
			continue
		}
		var run jobs.Run
		var summary jobs.ActivitySummary
		var launch struct {
			Engine   string   `json:"engine"`
			Repo     string   `json:"repo"`
			Worktree string   `json:"worktree"`
			Args     []string `json:"args"`
		}
		if b, err := os.ReadFile(record); err != nil || json.Unmarshal(b, &run) != nil || run.JobID == "" || run.Started.IsZero() {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, "activity-summary.json")); err == nil {
			_ = json.Unmarshal(b, &summary)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "launch.json")); err == nil {
			_ = json.Unmarshal(b, &launch)
		}
		src := usageRunSource(ix, key)
		acc := &usageAcc{}
		day, offset := usageDayOf(run.Started)
		row := usageKey{Day: day, Offset: offset, Engine: launch.Engine, Model: usageJobModel(summary.Tokens, launch.Args), Folder: launch.Repo, Kind: usageKindJob, Job: run.JobID}
		switch t := summary.Tokens; {
		case t != nil:
			acc.add(row, usageTokens{Input: t.Input, CacheWrite: t.CacheWrite, CacheRead: t.CacheRead, Output: t.Output})
			// Only a run whose tokens are recorded can stand in for its history file.
			if launch.Worktree != "" {
				src.Windows = []usageWindow{{Ref: run.ID, What: "job " + run.JobID + " run " + run.ID, Folder: launch.Worktree, From: run.Started, To: run.Ended}}
			}
		case run.State.Terminal():
			row.Unreported = true
			acc.add(row, usageTokens{})
		}
		done := run.State.Terminal()
		added = append(added, src.replace(usageSig([]any{summary.Tokens, done}), acc)...)
		src.Final = done
	}
	return added
}

// usageJobModel is the model of a job run: the one the run reported; else the one in its recorded
// launch arguments; else usageJobModelUnknown.
func usageJobModel(t *jobs.TokenUsage, args []string) string {
	if t != nil && t.Model != "" {
		return t.Model
	}
	model := ""
	for i, a := range args[:max(0, len(args)-1)] {
		if a == "--model" || a == "-m" {
			model = args[i+1]
		}
	}
	if model == "" {
		return usageJobModelUnknown
	}
	return model
}
