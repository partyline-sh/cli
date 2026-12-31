package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Edited queued steps remain queued. Their new brief/config must be approved
// when the step is reached; saving never starts a contractor or a review.
type loopStepEdit struct {
	Brief    string      `json:"brief"`
	Config   *loopConfig `json:"config"`
	Approved bool        `json:"approved"`
}
type loopEditDraft struct {
	Brief  string      `json:"brief"`
	Config *loopConfig `json:"config"`
}
type loopEditView struct {
	Models      []string    `json:"models"`
	ID          string      `json:"id"`
	State       string      `json:"state"`
	Fingerprint string      `json:"fingerprint"`
	Revision    int         `json:"revision"`
	Brief       string      `json:"brief"`
	Config      *loopConfig `json:"config"`
	WholeBatch  bool        `json:"wholeBatch"`
}

func loopEditable(r *loopRun, plan int) bool {
	if clusterLoopID(r) != "" {
		return false
	}
	if plan == 0 {
		return r.State == loopAwaiting || r.State == loopAwaitYou
	}
	b, err := loadBatch(r.Batch)
	return err == nil && !b.Stopped && !b.Failed && plan > len(b.Runs) && plan <= len(b.Briefs)
}
func loopConfigForStep(b *loopBatch, step int) *loopConfig {
	if e, ok := b.Edits[step]; ok {
		return e.Config
	}
	return b.Config
}
func loopBriefForStep(b *loopBatch, step int) string {
	if e, ok := b.Edits[step]; ok {
		return e.Brief
	}
	return b.Briefs[step-1]
}
func loopEditRead(id string) (loopEditView, error) {
	target, plan, err := remoteLoopTarget(id)
	if err != nil {
		return loopEditView{}, err
	}
	var view loopEditView
	err = withRunLock(target, func(r *loopRun) error { var e error; view, e = loopEditViewLocked(r, plan, id); return e })
	return view, err
}
func loopEditViewLocked(r *loopRun, plan int, id string) (loopEditView, error) {
	if !loopEditable(r, plan) {
		return loopEditView{}, errors.New("edit is available only while waiting or queued; refresh the loop")
	}
	fingerprint, err := remoteLoopFingerprint(r)
	if err != nil {
		return loopEditView{}, err
	}
	v := loopEditView{Models: modelSpecs(), ID: id, State: r.State, Fingerprint: fingerprint, Revision: r.Revision, Brief: latestBrief(r), Config: r.Config}
	if r.Batch != "" {
		b, err := loadBatch(r.Batch)
		if err != nil {
			return v, err
		}
		if plan > 0 {
			v.State = "planned"
			v.Brief = loopBriefForStep(b, plan)
			v.Config = loopConfigForStep(b, plan)
		} else if batchPending(r) {
			v.WholeBatch = true
			v.Brief = b.Briefs[0]
			v.Config = b.Config
		}
	}
	// A legacy run has reviewer specs but no structured config yet.
	if v.Config == nil {
		engines, err := parseLoopEngines(r.Review)
		if err != nil {
			return v, err
		}
		v.Config = &loopConfig{Failover: true, Disputes: "ask"}
		for _, e := range engines {
			v.Config.Reviewers = append(v.Config.Reviewers, []string{e.String()})
		}
	}
	// The editor owns its copy; no draft can mutate the loaded run through a pointer.
	raw, _ := json.Marshal(v)
	var copy loopEditView
	err = json.Unmarshal(raw, &copy)
	return copy, err
}
func loopEditSave(id, fingerprint string, draft loopEditDraft) error {
	target, plan, err := remoteLoopTarget(id)
	if err != nil {
		return err
	}
	return withRunLock(target, func(r *loopRun) error { return loopEditSaveLocked(r, plan, id, fingerprint, draft) })
}
func loopEditSaveLocked(r *loopRun, plan int, id, fingerprint string, draft loopEditDraft) error {
	if !loopEditable(r, plan) {
		return errors.New("the loop started or stopped; no changes were saved")
	}
	current, err := remoteLoopFingerprint(r)
	if err != nil {
		return err
	}
	if fingerprint == "" || fingerprint != current {
		return errors.New("the loop changed since the editor opened; refresh and review again")
	}
	if len(draft.Brief) > 64<<10 {
		return errors.New("brief must be under 64 KiB")
	}
	if err := validateBrief(draft.Brief); err != nil {
		return err
	}
	if err := briefIsText(draft.Brief); err != nil {
		return err
	}
	if draft.Config == nil {
		return errors.New("model settings are required")
	}
	if err := draft.Config.validate(); err != nil {
		return err
	}
	draft.Brief = strings.TrimSpace(draft.Brief) + "\n"
	if r.Batch != "" {
		return withBatch(r.Batch, func(b *loopBatch) error {
			latest, e := remoteLoopFingerprint(r)
			if e != nil {
				return e
			}
			if latest != fingerprint {
				return errors.New("the batch changed; reopen the editor")
			}
			if b.Stopped || b.Failed {
				return errors.New("batch is no longer available")
			}
			if plan > 0 {
				if plan <= len(b.Runs) || plan > len(b.Briefs) {
					return errors.New("queued step has started; no changes were saved")
				}
				if b.Edits == nil {
					b.Edits = map[int]loopStepEdit{}
				}
				b.Edits[plan] = loopStepEdit{Brief: draft.Brief, Config: draft.Config}
				return nil
			}
			if batchPending(r) {
				b.Briefs[0], b.Config = draft.Brief, draft.Config
				r.Config = draft.Config
				return loopEditWriteRun(r, batchDocument(b, "Edited by the person; awaiting approval."))
			}
			if b.Edits == nil {
				b.Edits = map[int]loopStepEdit{}
			}
			b.Edits[r.Step] = loopStepEdit{Brief: draft.Brief, Config: draft.Config}
			r.Config = draft.Config
			return loopEditWriteRun(r, draft.Brief)
		})
	}
	r.Config = draft.Config
	return loopEditWriteRun(r, draft.Brief)
}
func loopEditWriteRun(r *loopRun, brief string) error {
	r.Revision++
	r.Free++ // explicit person edits do not consume the agent revision budget
	if err := os.WriteFile(loopFile(r.ID, fmt.Sprintf("brief-%d.md", r.Revision)), []byte(brief), 0600); err != nil {
		return err
	}
	r.State, r.Note, r.Recheck = loopAwaiting, "Edited by the person; awaiting approval", true
	// save, not set: set can wake automatic decisions and resume a waiting loop.
	return r.save(loopEvent{Type: "person_edited", Note: r.Note, Data: map[string]any{"revision": r.Revision}})
}

func loopEditedStepApproved(r *loopRun) error {
	if r.Batch == "" {
		return nil
	}
	return withBatch(r.Batch, func(b *loopBatch) error {
		e, ok := b.Edits[r.Step]
		if !ok {
			return nil
		}
		if e.Brief != latestBrief(r) || configHash(e.Config) != configHash(r.Config) {
			return errors.New("edited step changed before approval")
		}
		e.Approved = true
		b.Edits[r.Step] = e
		return nil
	})
}
