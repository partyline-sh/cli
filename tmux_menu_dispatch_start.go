package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"partyline.sh/partyline/internal/gitwt"
)

// What the new-task form does on this machine. The session is the one `ptln new <engine> <dir>
// [--model <id>] [--worktree <name>]` builds (newSessionSpec, startOnModel) and is opened the way
// every session is (tmuxMerge: the boundary's launch check and the read block), as a new tab
// that does not take focus. The task is never put on a command line.

// dispatchEngines are the engines a task can be typed into: the typing waits for an idle, empty
// prompt, and those are the two prompts partyline can read (backlogOwnEngines, chat_tmux.go).
var dispatchEngines = backlogOwnEngines

// dispatchRefusal says why a task cannot start on engine, or "".
func dispatchRefusal(engine string) string {
	if slices.Contains(dispatchEngines, engine) {
		return ""
	}
	return fmt.Sprintf("a task cannot be typed into %s: partyline waits for an empty prompt before it types, and it can read only the prompts of %s. Start it with n and type the task there",
		termSafe(engine), strings.Join(dispatchEngines, " and "))
}

// dispatchEngine is the engine the box starts on: the one N launches, where a task can be typed
// into it, else the first that can.
func dispatchEngine() string {
	if e := quickNewEngine(); dispatchRefusal(e) == "" {
		return e
	}
	return dispatchEngines[0]
}

// The seams a test stands in for: opening the tab and leaving the task on it.
var (
	dispatchOpen  = func(sp Spec) (string, error) { return tmuxMerge([]Spec{sp}) }
	dispatchLeave = func(pane string, p dispatchPending) error {
		return tmuxCmd("set-option", "-p", "-t", pane, dispatchPaneOption, p.encode()).Run()
	}
)

// menuDispatchStart starts a session for req and leaves its task to be typed. A refusal (an
// engine a task cannot be typed into, a model the engine cannot take, a data boundary) comes
// before a worktree is made; the launch itself asks the boundary again in tmuxMerge.
func menuDispatchStart(req dispatchRequest) (string, error) {
	if why := dispatchRefusal(req.engine); why != "" {
		return "", errors.New(why)
	}
	task := dispatchPending{Prompt: strings.TrimSpace(dispatchText(req.prompt))}
	if task.Prompt == "" || len([]rune(task.Prompt)) > dispatchPromptMax {
		return "", fmt.Errorf("a task is one line of at most %d characters", dispatchPromptMax)
	}
	ask, err := startOnModel(Spec{Label: req.engine, Argv: []string{launcherEngineBin(req.engine)}, Dir: req.dir}, req.model)
	if err != nil {
		return "", err
	}
	if err := boundaryAllowsLaunch(&ask); err != nil {
		return "", err
	}
	if req.worktree {
		if _, err := gitwt.RepoRoot(req.dir); err != nil {
			return "", errors.New(worktreeNeedsRepo(req.dir) + ": switch Worktree off to start in the folder itself, or choose another folder")
		}
	}
	spec, err := dispatchSpec(req, time.Now())
	if err != nil {
		return "", err
	}
	pane, err := dispatchOpen(spec)
	if err != nil {
		return "", err
	}
	// The wait for its prompt starts now, not before the worktree was made; and the task is for
	// this process only (dispatchDeliver).
	task.Label, task.At = spec.Label, time.Now()
	if task.PID, task.Started = dispatchProc(pane); task.PID <= 0 || task.Started == "" {
		return "", fmt.Errorf("%s is open, and its process could not be read, so the task was not left for it: type it there", spec.Label)
	}
	if err := dispatchLeave(pane, task); err != nil {
		return "", fmt.Errorf("%s is open, and the task could not be left for it (%v): type it there", spec.Label, err)
	}
	ensureWatcher() // it types the task
	return fmt.Sprintf("started %s in %s; the task is typed when its prompt is ready", termSafe(spec.Label), termSafe(tildeHome(spec.Dir))), nil
}

// dispatchSpec is the session for req: `ptln new`'s own, in a new worktree named for the moment
// when asked for one, with no permission flags (the flow's first choice) and on req's model.
func dispatchSpec(req dispatchRequest, now time.Time) (Spec, error) {
	worktree := ""
	if req.worktree {
		worktree = "task-" + now.Format("0102-150405")
	}
	spec, err := newSessionSpec(req.engine, req.dir, "", worktree, "", false, true, 0)
	if err != nil {
		return Spec{}, err
	}
	return startOnModel(spec, req.model)
}

// pickerRun runs one of the new-session flow's own forms while the menu's program stands aside
// (tea.Exec), so the menu is still there when the form closes.
type pickerRun func()

func (p pickerRun) Run() error        { p(); return nil }
func (pickerRun) SetStdin(io.Reader)  {}
func (pickerRun) SetStdout(io.Writer) {}
func (pickerRun) SetStderr(io.Writer) {}
func pickWith(run func() dispatchPicked) tea.Cmd {
	var got dispatchPicked
	return tea.Exec(pickerRun(func() { got = run() }), func(error) tea.Msg { return got })
}

// menuDispatchActions is the box on this machine.
func menuDispatchActions() *menuDispatchActs {
	return &menuDispatchActs{
		engine: dispatchEngine,
		home: func() string {
			dir, _ := os.Getwd()
			return dir
		},
		engines: newSessionEngines,
		place:   dispatchHead,
		bound:   dispatchBoundFor,
		models:  sessionModelIDs,
		pickFolder: func(current string) tea.Cmd {
			return pickWith(func() dispatchPicked {
				dir, ok := promptDir(current)
				return dispatchPicked{field: "folder", value: dir, ok: ok}
			})
		},
		pickModel: func(engine string) tea.Cmd {
			return pickWith(func() dispatchPicked {
				model, ok := pickSessionModel(engine)
				return dispatchPicked{field: "model", value: model, ok: ok}
			})
		},
		refuse: dispatchRefusal,
		start:  menuDispatchStart,
		reload: tmuxMenuItems,
		load:   loadDispatchChoice,
		save:   saveDispatchChoice,
	}
}

// dispatchBranch is the branch checked out in dir's repository, "" when dir is in no repository
// or HEAD is detached.
func dispatchBranch(dir string) string {
	branch, _ := dispatchHead(dir)
	return branch
}

// dispatchHead is the branch checked out in dir's repository ("" when HEAD is detached) and
// whether dir is in a repository at all, read from its HEAD file. No git process: it is read as
// the selection moves.
func dispatchHead(dir string) (branch string, repo bool) {
	for d := dir; d != ""; d = filepath.Dir(d) {
		git := filepath.Join(d, ".git")
		if fi, err := os.Stat(git); err == nil {
			if !fi.IsDir() { // a linked worktree's .git is a file: "gitdir: <path>"
				b, _ := os.ReadFile(git)
				git = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "gitdir:"))
				if !filepath.IsAbs(git) {
					git = filepath.Join(d, git)
				}
			}
			head, _ := os.ReadFile(filepath.Join(git, "HEAD"))
			branch, found := strings.CutPrefix(strings.TrimSpace(string(head)), "ref: refs/heads/")
			if !found {
				return "", true
			}
			return branch, true
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	return "", false
}
