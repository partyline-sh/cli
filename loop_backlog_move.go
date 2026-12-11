package main

import (
	"errors"
	"fmt"
)

// Moving a backlog item: the one way its order changes, and only the local page asks for it
// (board_web.go). An item that has not started moves to before or after another item of its own
// repository. Order is each item's order key within its repository; a move gives the moved item
// the key its new place needs and shifts only the items after it whose keys would collide.

// backlogMove puts item id before or after item target, under the backlog's lock. Two moves at
// once both apply, in the order they got the lock.
func backlogMove(id, target, place string) error {
	return withBacklog(func(b *backlog) error { return b.move(id, target, place) })
}

func (b *backlog) move(id, target, place string) error {
	if place != "before" && place != "after" {
		return errors.New(`a move is "before" or "after" another item`)
	}
	it, to := b.find(id), b.find(target)
	switch {
	case it == nil:
		return fmt.Errorf("%q is not a backlog item: only backlog items move, and a planned step of an approved batch keeps its order", id)
	case to == nil:
		return fmt.Errorf("%q is not a backlog item to move next to", target)
	case id == target:
		return errors.New("an item cannot be moved next to itself")
	case it.Repo != to.Repo:
		return fmt.Errorf("%s and %s are in different repositories: an item moves only within its own repository's list", id, target)
	case it.Status != "":
		return fmt.Errorf("%s has started (%s) and no longer moves", id, it.state())
	case it.pinned():
		return fmt.Errorf("%s has a session opened for it and no longer moves", id)
	}
	// The repository's list without the moved item, and where in it the item goes.
	var rest []*backlogItem
	for _, other := range b.sorted(it.Repo) {
		if other.ID != id {
			rest = append(rest, b.find(other.ID))
		}
	}
	at := 0
	for i, other := range rest {
		if other.ID == target {
			at = i
			if place == "after" {
				at = i + 1
			}
		}
	}
	for _, other := range rest[at:] {
		if other.pinned() {
			return fmt.Errorf("%s is being started (a session is open for it, or its loop is starting): nothing moves ahead of it", other.ID)
		}
	}
	if at == 0 {
		it.Order = rest[0].Order - 1 // room before the first is always there
		return nil
	}
	it.Order = rest[at-1].Order + 1
	// Only the items after it whose keys the new one reaches are rewritten.
	last := it.Order
	for _, other := range rest[at:] {
		if other.Order > last {
			break
		}
		other.Order = last + 1
		last = other.Order
	}
	return nil
}
