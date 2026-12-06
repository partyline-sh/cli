package main

import "partyline.sh/partyline/internal/jobs"

// jobsBlockedUntilAccepted is how the overview and Schedule name a job whose ended run
// still holds its lock: the watcher and Start refuse new runs until it is accepted.
const jobsBlockedUntilAccepted = "blocked until accepted"

// jobsLockedTerminal returns the ended run that still holds the job's lock (an unverified
// stop, or unknown and not accepted), or nil. A running run is not "locked terminal".
func jobsLockedTerminal(r jobRow) *jobs.Run {
	if r.Active != nil {
		if r.Active.State.Terminal() && r.Active.HoldsLock() {
			return r.Active
		}
		return nil
	}
	history := jobsRowHistory(r)
	for i := range history {
		if history[i].State.Terminal() && history[i].HoldsLock() {
			return &history[i]
		}
	}
	return nil
}
