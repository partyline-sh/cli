package main

import (
	"fmt"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

// A loop's state changes reach a connected phone on the live channel only. When a run enters a
// state that needs the person, or ends, one short message is queued for the phone's mailbox in
// the "loops" conversation, so a phone that is not connected learns of it. Rounds and every other
// state change queue nothing.

// loopNeedsPerson is that state in plain words, or "" when the change is not one to tell the
// person about. prev is the state the run was in; evType, the event that recorded the change.
func loopNeedsPerson(r *loopRun, prev, evType string) string {
	if r.Remote != nil || r.State == prev {
		return ""
	}
	switch r.State {
	case loopFailed:
		return "failed"
	case loopPaused:
		// A pause with a known reset resumes by itself (pausedResume); the rest wait for a person.
		if r.PausedUntil.IsZero() {
			return "paused, waiting for you"
		}
	case loopAwaiting:
		if !loopsDecide() {
			return "waiting for your approval"
		}
	case loopAwaitYou:
		if !loopsDecide() {
			return "waiting for your decision"
		}
	case loopPRReady:
		// Not a batch step with steps after it, and not a batch the person has just stopped.
		if evType != "batch_stopped" && !batchContinues(r) {
			return "finished and ready"
		}
	}
	return ""
}

// loopAlertPerson queues the message. It goes through remoteQueueMessages, the gate every
// mailbox message passes: only phones with delivery on receive it, only while the loops
// conversation is turned on, and never for a loop in a data boundary. A
// failure here never fails the loop's state change, which is already saved.
func loopAlertPerson(r *loopRun, prev, evType string) {
	what := loopNeedsPerson(r, prev, evType)
	if what == "" {
		return
	}
	phones, err := remotePhones()
	if err != nil || len(phones) == 0 {
		return
	}
	var recipients []mailbox.Recipient
	for _, p := range phones {
		recipients = append(recipients, mailbox.Recipient{Route: p.ID, Mailbox: p.Mailbox, Enabled: p.DeliveryEnabled})
	}
	_ = remoteQueueMessages([]mailbox.Message{loopAlertMessage(r, what, time.Now().UTC())}, recipients)
}

// loopAlertMessage is titled with the loop's own title and its state; the text adds the run's note.
func loopAlertMessage(r *loopRun, what string, now time.Time) mailbox.Message {
	return mailbox.Message{
		// Its title and note are the loop's own text, so it is withheld for a loop in a data
		// boundary by the rule every mailbox delivery follows: decided by its origin when queued
		// and again when sealed (remoteDeliveryIncluded).
		Origin: r.Repo,
		Alert:  pushAlertOn(alertLoop), V: 1, Conversation: "loops", ID: fmt.Sprintf("%s:%d", r.ID, now.UnixNano()), Rev: 1,
		At: now.Format(time.RFC3339Nano), Kind: "agent",
		Title: loopAlertCut(tabTitle(r), 120) + ": " + what,
		Text:  "Loop " + r.ID + " " + what + ". " + loopAlertCut(r.Note, 400),
	}
}

// loopAlertCut is s on one line, at most n characters: a cut inside a character would make the
// message invalid and it would not be queued.
func loopAlertCut(s string, n int) string {
	r := []rune(termSafe(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}
