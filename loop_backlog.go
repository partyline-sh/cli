package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The loop backlog: work that has not started, for every repository, in the order it will run. An
// item is a one-line idea, a finished brief, or a batch of briefs. It lives in
// ~/.partyline/loops/backlog.json, outside every repository, and holds a copy of each brief taken
// when the item was added, so editing the file it came from later changes nothing here.

const (
	backlogIdea  = "idea"
	backlogBrief = "brief"
	backlogBatch = "batch"
)

type backlogItem struct {
	ID   string `json:"id"`
	Repo string `json:"repo"` // the repository's git common directory, as loops identify one
	// Where its loop builds (loop_backlog_checkout.go): the checkout it was added from, or its brief
	// was attached from, and the branch checked out there at that moment.
	Checkout string      `json:"checkout,omitempty"`
	Branch   string      `json:"branch,omitempty"`
	Title    string      `json:"title"`
	Kind     string      `json:"kind"`
	Idea     string      `json:"idea,omitempty"`
	Briefs   []string    `json:"briefs,omitempty"` // one for a brief, the steps in order for a batch
	Checks   []string    `json:"checks,omitempty"`
	Config   *loopConfig `json:"config,omitempty"`
	AddedBy  string      `json:"added_by"` // "person" or "session"
	Added    time.Time   `json:"added"`
	Order    int         `json:"order"` // its place within its repository; nothing here changes it
	// Where it is (loop_backlog_start.go): "" waiting, an idea's brief being written, or its loop
	// being started; and why its last start failed.
	Status   string    `json:"status,omitempty"`
	StatusAt time.Time `json:"status_at,omitzero"` // when a start began, to notice one that never finished
	Reason   string    `json:"reason,omitempty"`
	// Cause is a code beside Reason for the failures something acts on later; "" for the rest
	// (loop_backlog_own.go). Opened is the session the queue opened for the item.
	Cause  string         `json:"cause,omitempty"`
	Opened *backlogOpened `json:"opened,omitempty"`
	// Written by the automatic start for the item at the top of a repository with the switch on
	// (loop_backlog_auto.go): what holds it from starting by itself, and what else its card notes.
	Held string `json:"held,omitempty"`
	Note string `json:"note,omitempty"`
	// The session that added it or gave it its brief: the one its loop belongs to when it is
	// started from the board, which is no session itself.
	Session *loopSession `json:"session,omitempty"`

	unknown map[string]json.RawMessage // members of the file this build has no field for
}

type backlog struct {
	Items []backlogItem `json:"items"`
	// Auto is the repositories, by git common directory, whose next item starts by itself when
	// their loop finishes. Off unless turned on.
	Auto map[string]bool `json:"auto,omitempty"`
	// Own is the repositories, by git common directory, whose queue opens a session for an item
	// whose own session is gone, and the engine named for it ("" for the item's session's engine).
	Own map[string]string `json:"own_session,omitempty"`

	unknown map[string]json.RawMessage
}

func backlogPath() string { return filepath.Join(loopsDir(), "backlog.json") }

// label is what a card and `ls` call the item: "idea", "brief" or "batch of N".
func (it backlogItem) label() string {
	if it.Kind == backlogBatch {
		return fmt.Sprintf("batch of %d", len(it.Briefs))
	}
	return termSafe(it.Kind) // the file's own word, when it is none of ours
}

// state is where the item is, in a word or two: waiting, being written, starting, not started, or
// held from starting by itself.
func (it backlogItem) state() string {
	switch {
	case it.Reason != "":
		return "not started"
	case it.Status == backlogWriting:
		return "being written"
	case it.Status == backlogStarting:
		return "starting"
	case it.Held != "":
		return "held"
	}
	return "waiting"
}

// why is the reason it did not start, or what holds it from starting by itself.
func (it backlogItem) why() string {
	switch it.state() {
	case "not started":
		return it.Reason
	case "held":
		return it.Held
	}
	return ""
}

// where is its state, with the reason when there is one and what else its card notes.
func (it backlogItem) where() string {
	s := it.state()
	if why := it.why(); why != "" {
		s += ": " + why
	}
	if note := it.note(); note != "" {
		s += " · " + note
	}
	return s
}

// note is what else the card says: what the automatic start noted, and for a brief or batch no
// session is bound to, how to give it one. A loop belongs to a session working in its checkout.
func (it backlogItem) note() string {
	if it.Kind != backlogIdea && it.Session == nil && it.Reason == "" && it.Checkout != "" {
		return strings.TrimPrefix(it.Note+" · "+backlogBindAdvice(it), " · ")
	}
	return it.Note
}

// backlogBindAdvice is how an item gets a session.
func backlogBindAdvice(it backlogItem) string {
	return fmt.Sprintf("run `ptln loop backlog start %s` from a session in %s", termSafe(it.ID), it.Checkout)
}

func (b *backlog) remove(id string) bool {
	for i := range b.Items {
		if b.Items[i].ID == id {
			b.Items = append(b.Items[:i], b.Items[i+1:]...)
			return true
		}
	}
	return false
}

func (b *backlog) find(id string) *backlogItem {
	for i := range b.Items {
		if b.Items[i].ID == id {
			return &b.Items[i]
		}
	}
	return nil
}

// sorted is the items in the order they run: by repository, then each repository's own order.
// repo narrows it to one repository's common directory; "" is every repository.
func (b *backlog) sorted(repo string) []backlogItem {
	var out []backlogItem
	for _, it := range b.Items {
		if repo == "" || it.Repo == repo {
			out = append(out, it)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Repo != out[j].Repo {
			if a, c := commonDirName(out[i].Repo), commonDirName(out[j].Repo); a != c {
				return a < c
			}
			return out[i].Repo < out[j].Repo
		}
		return out[i].Order < out[j].Order
	})
	return out
}

// backlogAdd stores a new item at the bottom of its repository's list and returns it with its id.
func backlogAdd(it backlogItem) (backlogItem, error) {
	err := withBacklog(func(b *backlog) error {
		for it.ID = newLoopID(); b.find(it.ID) != nil; {
			it.ID = newLoopID()
		}
		it.Order = 1
		for _, other := range b.Items {
			if other.Repo == it.Repo && other.Order >= it.Order {
				it.Order = other.Order + 1
			}
		}
		it.Added = time.Now().UTC()
		b.Items = append(b.Items, it)
		return nil
	})
	return it, err
}

// backlogEdit changes item id under the lock; change's error leaves the item as it was.
func backlogEdit(id string, change func(it *backlogItem) error) error {
	return withBacklog(func(b *backlog) error {
		it := b.find(id)
		if it == nil {
			return fmt.Errorf("no backlog item %q; `ptln loop backlog ls` lists them", id)
		}
		return change(it)
	})
}

func backlogRemove(id string) error {
	return withBacklog(func(b *backlog) error {
		if !b.remove(id) {
			return fmt.Errorf("no backlog item %q; `ptln loop backlog ls` lists them", id)
		}
		return nil
	})
}

// backlogRepo is the git common directory of the repository dir is in: what an item is filed under.
func backlogRepo(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	out, err := gitMem(abs, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || strings.TrimSpace(out) == "" {
		return "", fmt.Errorf("%s is not in a git repository", dir)
	}
	return strings.TrimSpace(out), nil
}
