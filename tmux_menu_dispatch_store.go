package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	eng "partyline.sh/partyline/internal/engine"
)

// The choice the new-task form was last saved or started with, kept in
// ~/.partyline/dispatch.json so the next menu's box starts on it. It is what was last used, not a
// setting: nothing else reads it, and a value that no longer holds (an engine a task cannot be
// typed into, a folder that is gone) is dropped on read.

type dispatchSaved struct {
	Engine   string `json:"engine,omitempty"`
	Model    string `json:"model,omitempty"`
	Folder   string `json:"folder,omitempty"` // "" follows the highlighted session
	Worktree bool   `json:"worktree,omitempty"`
}

func dispatchChoicePath() string { return filepath.Join(stateDir(), "dispatch.json") }

// loadDispatchChoice is the kept choice; none kept, or a file that cannot be read, is no choice.
func loadDispatchChoice() dispatchChoice {
	var s dispatchSaved
	b, err := os.ReadFile(dispatchChoicePath())
	if err != nil || json.Unmarshal(b, &s) != nil {
		return dispatchChoice{}
	}
	c := dispatchChoice{worktree: s.Worktree}
	if dispatchRefusal(s.Engine) == "" {
		c.engine = s.Engine
		if s.Model != "" && eng.ValidateModel(s.Model) == nil {
			c.model = s.Model
		}
	}
	if fi, err := os.Stat(s.Folder); err == nil && fi.IsDir() && filepath.IsAbs(s.Folder) {
		c.dir = s.Folder
	}
	return c
}

// saveDispatchChoice keeps c for the next menu, in a file only this user can read.
func saveDispatchChoice(c dispatchChoice) error {
	b, err := json.MarshalIndent(dispatchSaved{Engine: c.engine, Model: c.model, Folder: c.dir, Worktree: c.worktree}, "", "  ")
	if err != nil {
		return err
	}
	return relayPrivateFile(dispatchChoicePath(), append(b, '\n'))
}
