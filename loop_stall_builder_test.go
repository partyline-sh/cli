package main

import (
	"strings"
	"testing"
	"time"
)

func TestStallBuilderUsesEarlyExitRecovery(t *testing.T) {
	for _, revised := range []bool{false, true} {
		t.Run(map[bool]string{false: "early exit", true: "revised brief"}[revised], func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			r, now := stallRun(t, loopBuilding)
			r.BuildRevision = r.Revision
			if revised {
				r.Revision++
			}
			if err := r.save(loopEvent{Type: "builder_started"}); err != nil {
				t.Fatal(err)
			}
			before := len(startedBuilders)
			stallTick(t, r.ID, now, nil)
			r = stallTick(t, r.ID, now.Add(16*time.Minute), nil)
			if len(startedBuilders) != before+1 {
				t.Fatal("builder not restarted")
			}
			if revised {
				if r.BuildFails != 0 || !strings.Contains(startedBuilders[before], "brief was revised") {
					t.Fatal("revision recovery differs", r)
				}
			} else if r.BuildFails != 1 {
				t.Fatal("early exit not counted", r.BuildFails)
			}
		})
	}
	t.Run("round limit", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		r, now := stallRun(t, loopBuilding)
		r.Round = loopMaxRounds
		if err := r.save(loopEvent{Type: "ready"}); err != nil {
			t.Fatal(err)
		}
		before := len(startedBuilders)
		stallTick(t, r.ID, now, nil)
		r = stallTick(t, r.ID, now.Add(16*time.Minute), nil)
		if r.State != loopFailed || len(startedBuilders) != before {
			t.Fatal("round limit bypassed", r)
		}
	})
}
