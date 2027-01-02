package main

import (
	"fmt"
	"strings"
)

const (
	loopModeQuick    = "quick"
	loopModeStandard = "standard"
	loopModeStrict   = "strict"
)

const loopModeGuidance = "Use Quick only by explicit opt-in for low-risk copy, styling, or an isolated fix. Default to Standard. Use Strict for authorization, boundaries, credentials, deletion, migrations, scheduling, or external effects. Choose the safer path if scope is uncertain."

func loopModeDescription(mode string) string {
	switch mode {
	case loopModeQuick:
		return "Quick — targeted checks, required acceptance, and one independent reviewer"
	case loopModeStrict:
		return "Strict — full relevant checks, required acceptance, and two independent reviewers; unresolved blockers require a human decision"
	default:
		return "Standard — approved checks, acceptance, and all configured reviewer slots"
	}
}

func (c *loopConfig) validateMode() error {
	switch c.Mode {
	case "", loopModeStandard:
		return nil
	case loopModeQuick:
		if len(c.Reviewers) != 1 {
			return fmt.Errorf("config: quick mode requires exactly one independent reviewer slot")
		}
		if err := c.validateQuickBuilders(configBuilders(c)); err != nil {
			return err
		}
	case loopModeStrict:
		primary := make(map[string]bool)
		for _, slot := range c.Reviewers {
			if len(slot) > 0 {
				engine, _, _ := strings.Cut(slot[0], ":")
				primary[engine] = true
			}
		}
		if len(primary) < 2 {
			return fmt.Errorf("config: strict mode needs primary reviewers from two different engines")
		}
	default:
		return fmt.Errorf("config: mode must be quick, standard or strict")
	}
	return nil
}

func (c *loopConfig) validateQuickBuilders(builders []string) error {
	if c == nil || c.Mode != loopModeQuick || len(c.Reviewers) != 1 {
		return nil
	}
	for _, b := range builders {
		for _, reviewer := range c.Reviewers[0] {
			if modelProvider(b) == modelProvider(reviewer) {
				return fmt.Errorf("config: Quick builder %s and reviewer %s must use different engines", b, reviewer)
			}
		}
	}
	return nil
}

func (r *loopRun) strictMode() bool { return r.Config != nil && r.Config.Mode == loopModeStrict }

func reviewModeProblem(r *loopRun, reviews []loopReview) string {
	if r.Config == nil || r.Config.Mode == "" || r.Config.Mode == loopModeStandard {
		return ""
	}
	engines := make(map[string]bool)
	for _, review := range reviews {
		if review.Error == "" && review.Verdict != "unverified" {
			engines[modelProvider(review.Engine)] = true
		}
	}
	if r.strictMode() && len(engines) < 2 {
		return "Strict requires completed reviews from two different engines"
	}
	if r.Config.Mode == loopModeQuick {
		builder := r.BuilderEngine
		if builder == "" {
			builder = r.SessionEngine
		}
		if builder != "" && engines[modelProvider(builder)] {
			return "Quick requires a reviewer from a different engine than the builder"
		}
	}
	return ""
}

// Keep the independent primary when Strict paused because another slot fell back to its engine.
// The fallback must be retried when the primary becomes available.
func invalidateConflictingReviews(r *loopRun, prefix string, reviews []loopReview) {
	if !r.strictMode() || len(reviews) != len(r.Config.Reviewers) {
		return
	}
	for i, rv := range reviews {
		model := r.Config.Reviewers[i][0]
		if modelProvider(rv.Engine) != modelProvider(model) {
			var saved loopReview
			file := loopSlotReviewFile(prefix, i, model)
			readLoopJSON(r.ID, file, &saved)
			if saved.CacheKey != "" {
				saved.CacheKey = ""
				writeLoopJSON(r.ID, file, saved)
			}
		}
	}
}

func modelProvider(spec string) string {
	name, _, _ := strings.Cut(spec, ":")
	return name
}

// Quick cannot approve changes to recognizable high-risk files, even when the approved brief
// described a low-risk edit. The reviewer separately checks behavior and changes in scope.
func quickScopeProblem(r *loopRun, snap *loopSnapshot) string {
	if r.Config == nil || r.Config.Mode != loopModeQuick {
		return ""
	}
	paths, err := gitLoop(r.Repo, "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", snap.Base, snap.Tree)
	if err != nil {
		return "could not determine the scope of the Quick change"
	}
	for _, path := range strings.Split(strings.ToLower(paths), "\x00") {
		parts := strings.FieldsFunc(path, func(c rune) bool { return strings.ContainsRune("/._-", c) })
		for _, part := range parts {
			switch part {
			case "auth", "authorization", "credential", "credentials", "secret", "secrets", "boundary", "boundaries", "sandbox", "scheduler", "schedules", "migration", "migrations", "delete", "delivery", "deliveries", "webhook":
				return "Quick is ineligible for a high-risk file change: " + termSafe(path)
			}
		}
	}
	return ""
}
