package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
)

// The backlog file: its lock, reading it, and writing it without losing what this build does not
// know. A newer build may have written fields this one has no name for; they are kept as they are.

// errBacklogBusy: the backlog is locked by another process and the caller chose not to wait.
var errBacklogBusy = errors.New("the backlog is busy")

// withBacklog runs fn on the backlog as it is on disk, holding its lock, and writes the result
// atomically, as a batch's state is (withBatch).
func withBacklog(fn func(b *backlog) error) error { return lockBacklog(true, fn) }

// tryBacklog is withBacklog for the watcher's tick, which must not wait: a start holds the lock
// for as long as it runs. It returns errBacklogBusy when the lock is held.
func tryBacklog(fn func(b *backlog) error) error { return lockBacklog(false, fn) }

func lockBacklog(wait bool, fn func(b *backlog) error) error {
	if err := os.MkdirAll(loopsDir(), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(loopsDir(), "backlog.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		if !wait && errors.Is(err, syscall.EWOULDBLOCK) {
			return errBacklogBusy
		}
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	b, err := loadBacklog()
	if err != nil {
		return err
	}
	if err := fn(b); err != nil {
		return err
	}
	return b.save()
}

// loadBacklog reads the backlog. No file is an empty backlog, and reading never creates one. An
// item the file is wrong about (edited by hand into something that cannot start) is kept, with
// that as the reason on its card.
func loadBacklog() (*backlog, error) {
	data, err := os.ReadFile(backlogPath())
	if os.IsNotExist(err) {
		return &backlog{}, nil
	}
	if err != nil {
		return nil, err
	}
	var b backlog
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("the backlog file %s cannot be read: %v", backlogPath(), err)
	}
	for i := range b.Items {
		it := &b.Items[i]
		switch wrong := it.invalid(); {
		case wrong != "":
			it.Status, it.Reason, it.Cause = "", backlogInvalid+wrong, ""
		case strings.HasPrefix(it.Reason, backlogInvalid):
			it.Reason = "" // put right since
		}
	}
	return &b, nil
}

// backlogInvalid starts the reason on an item the file is wrong about.
const backlogInvalid = "the backlog file is wrong about this item: "

// invalid is what is wrong with an item as the file has it, "" for nothing.
func (it backlogItem) invalid() string {
	switch {
	case it.ID == "":
		return "it has no id"
	case it.Repo == "":
		return "it names no repository"
	case it.Kind == backlogIdea:
		return it.badID()
	case it.Kind == backlogBrief && len(it.Briefs) != 1:
		return fmt.Sprintf("a brief item holds one brief, and this holds %d", len(it.Briefs))
	case it.Kind == backlogBatch && len(it.Briefs) < 2:
		return fmt.Sprintf("a batch holds at least two briefs, and this holds %d", len(it.Briefs))
	case it.Kind != backlogBrief && it.Kind != backlogBatch:
		return fmt.Sprintf("its kind is %q, not idea, brief or batch", it.Kind)
	}
	return it.badID()
}

// badID is what is wrong with the item's id, "" for nothing. An id is typed into a session's
// prompt (loop_backlog_own.go) and put in commands the cards print: nothing but an id partyline
// generated may be one.
func (it backlogItem) badID() string {
	if !loopIDPattern.MatchString(it.ID) {
		return "its id is not one partyline made (six characters of 0-9 and a-f)"
	}
	return ""
}

// save writes the backlog atomically. Only for a caller holding the lock: withBacklog, or its fn
// when it has something to record before it is done.
func (b *backlog) save() error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	tmp := backlogPath() + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, backlogPath())
}

// backlogItemFields and backlogFields are the stored shapes without the methods below, so
// encoding/json reads and writes their fields the ordinary way.
type (
	backlogItemFields backlogItem
	backlogFields     backlog
)

func (it *backlogItem) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, (*backlogItemFields)(it)); err != nil {
		return err
	}
	it.unknown = unknownFields(data, reflect.TypeOf(backlogItemFields{}))
	return nil
}

func (it backlogItem) MarshalJSON() ([]byte, error) {
	return marshalWithUnknown(backlogItemFields(it), it.unknown)
}

func (b *backlog) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, (*backlogFields)(b)); err != nil {
		return err
	}
	b.unknown = unknownFields(data, reflect.TypeOf(backlogFields{}))
	return nil
}

func (b backlog) MarshalJSON() ([]byte, error) {
	return marshalWithUnknown(backlogFields(b), b.unknown)
}

// unknownFields is the members of the JSON object data that t has no field for.
func unknownFields(data []byte, t reflect.Type) map[string]json.RawMessage {
	var all map[string]json.RawMessage
	if json.Unmarshal(data, &all) != nil {
		return nil
	}
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		delete(all, name)
	}
	if len(all) == 0 {
		return nil
	}
	return all
}

// marshalWithUnknown is v as JSON with the members it was read with and has no field for.
func marshalWithUnknown(v any, unknown map[string]json.RawMessage) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil || len(unknown) == 0 {
		return data, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	for k, raw := range unknown {
		if _, known := all[k]; !known {
			all[k] = raw
		}
	}
	return json.Marshal(all)
}
