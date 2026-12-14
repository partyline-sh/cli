package main

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// nextJobsRun evaluates schedules already validated by jobs.Parse. Search civil
// days rather than UTC minutes: nonexistent wall times are omitted, and ambiguous
// wall times resolve to their earliest instant even when 'after' is in the repeat.
func nextJobsRun(expr, tz string, after time.Time) time.Time {
	runs := jobsScheduleRuns(expr, tz, after, time.Time{}, 1)
	if len(runs) == 0 {
		return time.Time{}
	}
	return runs[0]
}

// jobsScheduleRuns is the shared watcher/UI evaluator. A bounded range evaluates
// each civil day once, rather than reparsing and searching the same day per slot.
// before is exclusive; zero means the normal eight-year search horizon.
func jobsScheduleRuns(expr, tz string, after, before time.Time, limit int) []time.Time {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil
	}
	bounds := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	var allowed [5]map[int]bool
	for i, field := range fields {
		allowed[i] = map[int]bool{}
		for _, part := range strings.Split(field, ",") {
			base, stepText, hasStep := strings.Cut(part, "/")
			step := 1
			if hasStep {
				step, err = strconv.Atoi(stepText)
				if err != nil || step < 1 {
					return nil
				}
			}
			lo, hi := bounds[i][0], bounds[i][1]
			if base != "*" {
				a, z, isRange := strings.Cut(base, "-")
				lo, err = strconv.Atoi(a)
				if err != nil {
					return nil
				}
				hi = lo
				if isRange {
					hi, err = strconv.Atoi(z)
					if err != nil {
						return nil
					}
				} else if hasStep {
					hi = bounds[i][1]
				}
			}
			if lo < bounds[i][0] || hi > bounds[i][1] || lo > hi {
				return nil
			}
			for v := lo; v <= hi; {
				allowed[i][v] = true
				if step > hi-v {
					break
				} // avoid integer overflow for a valid, very large step
				v += step
			}
		}
	}
	if allowed[4][7] {
		allowed[4][0] = true
	}
	local := after.In(loc)
	// UTC carries civil dates here; it avoids skipped or repeated midnight in loc.
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	end := day.AddDate(8, 0, 1) // a leap day can be eight years away around a century
	if !before.IsZero() {
		localEnd := before.In(loc)
		end = time.Date(localEnd.Year(), localEnd.Month(), localEnd.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	}
	var runs []time.Time
	for ; day.Before(end); day = day.AddDate(0, 0, 1) {
		if !allowed[3][int(day.Month())] {
			continue
		}
		dom, dow := allowed[2][day.Day()], allowed[4][int(day.Weekday())]
		matches := dom && dow
		if !strings.HasPrefix(fields[2], "*") && !strings.HasPrefix(fields[4], "*") {
			matches = dom || dow
		}
		if !matches {
			continue
		}
		// Collect nearby offsets, including both sides of a DST transition. This also
		// handles half-hour transitions and skipped whole dates without assuming 1h.
		offsets := map[int]bool{}
		noon := time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, loc)
		for h := -48; h <= 48; h++ {
			_, offset := noon.Add(time.Duration(h) * time.Hour).Zone()
			offsets[offset] = true
		}
		var slots []time.Time
		for hour := 0; hour < 24; hour++ {
			if !allowed[1][hour] {
				continue
			}
			for minute := 0; minute < 60; minute++ {
				if !allowed[0][minute] {
					continue
				}
				wall := day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
				var first time.Time
				for offset := range offsets {
					candidate := wall.Add(-time.Duration(offset) * time.Second)
					l := candidate.In(loc)
					if l.Year() != day.Year() || l.Month() != day.Month() || l.Day() != day.Day() || l.Hour() != hour || l.Minute() != minute {
						continue
					}
					if first.IsZero() || candidate.Before(first) {
						first = candidate
					}
				}
				if !first.IsZero() && first.After(after) && (before.IsZero() || first.Before(before)) {
					slots = append(slots, first.In(loc))
				}
			}
		}
		sort.Slice(slots, func(i, j int) bool { return slots[i].Before(slots[j]) })
		for _, slot := range slots {
			runs = append(runs, slot)
			if limit > 0 && len(runs) >= limit {
				return runs
			}
		}
	}
	return runs
}
