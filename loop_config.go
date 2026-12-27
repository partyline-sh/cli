package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// A batch's model config (`ptln loop batch start --config <file>`): reviewer slots, each an ordered
// list of engine:model to fail over through, and whether to fail over at all. It is written into the
// batch document the person approves, so its hash is part of what they approved.

type loopConfig struct {
	Mode      string          `json:"mode,omitempty"`
	Jev       bool            `json:"jev,omitempty"`
	Reviewers [][]string      `json:"reviewers"`
	Failover  bool            `json:"failover"`
	Builder   json.RawMessage `json:"builder,omitempty"`
	// From the settings popup: the quality standard's text when it is not the built-in one, where it
	// came from, and how disputes are decided.
	Quality       string `json:"quality,omitempty"`
	QualitySource string `json:"quality_source,omitempty"`
	Disputes      string `json:"disputes,omitempty"` // "", "ask" or "arbiter"
	Arbiter       string `json:"arbiter,omitempty"`
	// ChecksContainer runs builder checks in this pinned Linux image (see loop_checks_container.go).
	ChecksContainer string `json:"checks_container,omitempty"`
	// ChecksNetwork attaches container checks to this internal Docker network instead of none.
	ChecksNetwork string `json:"checks_network,omitempty"`
}

// readLoopConfig reads and checks a config file; failover defaults to on.
func readLoopConfig(path string) (*loopConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := &loopConfig{Failover: true}
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if c.isOverlay() {
		// Only the checks settings: they are laid over the loop settings (ctrl-\ ,) at start, so
		// naming a checks image does not throw away the chosen reviewers, builder and standard.
		if len(c.Builder) > 0 || c.Quality != "" || c.QualitySource != "" || c.Disputes != "" || c.Arbiter != "" || c.Mode != "" || c.Jev {
			return nil, fmt.Errorf("config: no reviewer slots (a config without reviewers may set only checks_container and checks_network)")
		}
		if c.ChecksContainer == "" && c.ChecksNetwork == "" {
			return nil, fmt.Errorf("config: no reviewer slots")
		}
		return c, c.validateChecks()
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// isOverlay is a --config that names no reviewers: checks settings to apply over the loop settings.
func (c *loopConfig) isOverlay() bool { return c != nil && len(c.Reviewers) == 0 }

// withChecks returns base with the overlay's checks settings applied, validated as a whole.
func (c *loopConfig) withChecks(base *loopConfig) (*loopConfig, error) {
	if base == nil {
		return nil, fmt.Errorf("config: no reviewer slots")
	}
	merged := *base
	merged.ChecksContainer, merged.ChecksNetwork = c.ChecksContainer, c.ChecksNetwork
	return &merged, merged.validate()
}

func (c *loopConfig) validate() error {
	if err := c.validateMode(); err != nil {
		return err
	}
	if len(c.Reviewers) == 0 {
		return fmt.Errorf("config: no reviewer slots")
	}
	// The builders build every step: one engine:model, or a list in the order failover tries them.
	if len(c.Builder) > 0 {
		builders := configBuilders(c)
		if len(builders) == 0 {
			return fmt.Errorf("config: builder must be an engine:model or a list of them")
		}
		for _, b := range builders {
			if err := checkEngineModel("builder", b); err != nil {
				return fmt.Errorf("config: %w", err)
			}
		}
	}
	if err := c.validateChecks(); err != nil {
		return err
	}
	switch c.Disputes {
	case "", "ask":
	case "arbiter":
		if err := checkEngineModel("arbiter", c.Arbiter); err != nil {
			return fmt.Errorf("config: %w", err)
		}
	default:
		return fmt.Errorf("config: disputes must be ask or arbiter")
	}
	if len(c.Quality) > 64<<10 || termSafeLines(c.Quality) != c.Quality || termSafe(c.QualitySource) != c.QualitySource {
		return fmt.Errorf("config: quality must be plain text under 64 KB")
	}
	for i, slot := range c.Reviewers {
		if len(slot) == 0 {
			return fmt.Errorf("config: slot %d has no models", i+1)
		}
		for _, model := range slot {
			if err := checkEngineModel("reviewer", model); err != nil {
				return fmt.Errorf("config: %w", err)
			}
		}
	}
	return nil
}

// checkEngineModel refuses anything but claude or codex, with or without a model (claude:opus).
func checkEngineModel(role, model string) error {
	name, rest, hasModel := strings.Cut(model, ":")
	m, effort, _ := strings.Cut(rest, ":")
	if hasModel && m == "" || strings.ContainsAny(model, ",;\n\r\t ") || termSafe(model) != model || (name != "claude" && name != "codex") {
		return fmt.Errorf("invalid %s %q; use engine:model:effort, such as claude:opus:high or codex:gpt-5:medium", role, model)
	}
	return checkEffort(name, effort)
}

// configHash identifies a config, for the approval record.
func configHash(c *loopConfig) string {
	if c == nil {
		return ""
	}
	data, _ := json.Marshal(c)
	return briefHash(string(data))
}

// configDescription is the config as the person reads it in the approval popup.
func configDescription(c *loopConfig) string {
	var s strings.Builder
	fmt.Fprintln(&s, "review mode:", loopModeDescription(c.Mode))
	if c.Jev {
		fmt.Fprintln(&s, "Jev: observation enabled outside data boundaries")
	}
	for i, slot := range c.Reviewers {
		fmt.Fprintf(&s, "slot %d: %s\n", i+1, strings.Join(slot, " -> "))
	}
	fmt.Fprintf(&s, "failover: %t", c.Failover)
	if builders := configBuilders(c); len(builders) > 0 {
		fmt.Fprintf(&s, "\nbuilder: %s", strings.Join(builders, " -> "))
	}
	if c.QualitySource != "" {
		q := "built in"
		if c.Quality != "" {
			q = fmt.Sprintf("%s (sha256 %s)", c.QualitySource, briefHash(c.Quality)[:12])
		}
		fmt.Fprintf(&s, "\nquality standard: %s", q)
		// The text approved is the copy in the config: its first lines, so the file's state at
		// approval is what the person reads.
		if c.Quality != "" {
			lines := strings.Split(c.Quality, "\n")
			for i, l := range lines[:min(len(lines), 6)] {
				fmt.Fprintf(&s, "\n  > %s", l)
				if i == 5 && len(lines) > 6 {
					fmt.Fprintf(&s, "\n  > … %d more lines", len(lines)-6)
				}
			}
		}
	}
	switch c.Disputes {
	case "ask":
		s.WriteString("\ndisputes: ask me")
	case "arbiter":
		fmt.Fprintf(&s, "\ndisputes: arbiter %s", c.Arbiter)
	}
	return s.String()
}

// checkConfig refuses a run whose config is not the one approved with its batch.
func (r *loopRun) checkConfig() error {
	if r.Config != nil {
		if err := r.Config.validate(); err != nil {
			return err
		}
	}
	if r.Batch == "" {
		return nil
	}
	b, err := loadBatch(r.Batch)
	if err != nil {
		return err
	}
	if edit, ok := b.Edits[r.Step]; ok && !edit.Approved && r.State != loopAwaiting {
		return fmt.Errorf("edited step needs fresh approval")
	}
	if configHash(r.Config) != configHash(loopConfigForStep(b, r.Step)) || (len(b.Hashes) > 0 && b.ConfigHash != configHash(b.Config)) {
		return fmt.Errorf("batch config is not the one the user approved")
	}
	return nil
}

// validateChecks checks the container settings on their own.
func (c *loopConfig) validateChecks() error {
	if c.ChecksContainer != "" {
		if err := validCheckImage(c.ChecksContainer); err != nil {
			return fmt.Errorf("config: %w", err)
		}
	}
	if c.ChecksNetwork != "" {
		if c.ChecksContainer == "" {
			return fmt.Errorf("config: checks_network needs checks_container")
		}
		if err := validCheckNetwork(c.ChecksNetwork); err != nil {
			return fmt.Errorf("config: %w", err)
		}
	}
	return nil
}
