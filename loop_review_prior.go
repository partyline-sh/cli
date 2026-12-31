package main

import (
	"encoding/json"
	"fmt"
	"os"
)

// Freeze the input of each round before writing its result. If the controller
// dies after writing review-state but before applying the transition, a retry
// must use the same prior review and count this submission only once.
func loopReviewPrior(r *loopRun, n int, brief string) (loopReviewState, bool, error) {
	name := fmt.Sprintf("review-prior-%d.json", n)
	var prior struct {
		State loopReviewState `json:"state"`
		Brief string          `json:"brief"`
		Valid bool            `json:"valid"`
	}
	data, err := os.ReadFile(loopFile(r.ID, name))
	if err == nil {
		if err := json.Unmarshal(data, &prior); err != nil {
			return loopReviewState{}, false, err
		}
		if prior.Brief == briefHash(brief) {
			return prior.State, prior.Valid, nil
		}
	}
	if err != nil && !os.IsNotExist(err) {
		return loopReviewState{}, false, err
	}
	prior.Brief = briefHash(brief)
	prior.State, prior.Valid = lastReview(r, brief)
	if prior.State.Round >= n {
		// Legacy interrupted rounds have no frozen input. Re-review the whole
		// tree without treating this round's blockers as earlier findings, but
		// retain its completed-review count so retrying cannot evade the limit.
		count := 0
		if prior.State.Round == n && prior.State.Reviews > 0 {
			count = prior.State.Reviews - 1
		}
		prior.State, prior.Valid = loopReviewState{Reviews: count}, false
	}
	if err := writeJobsJSON(loopFile(r.ID, name), prior); err != nil {
		return loopReviewState{}, false, err
	}
	return prior.State, prior.Valid, nil
}
