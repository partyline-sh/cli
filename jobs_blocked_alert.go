package main

import (
	"fmt"
	"strings"
	"time"

	"partyline.sh/partyline/internal/jobs"
	"partyline.sh/partyline/internal/mailbox"
)

// A run that was stopped or timed out while some of its processes may still be going keeps its
// job's lock (jobs.Run.HoldsLock), so every later slot of that job is missed until the person
// accepts it. That must not happen silently: the supervisor queues one message for the phone, in
// the "jobs" conversation, when it records such a run, and every missed slot names the run.

// jobsName is the job's own name: the part of its ID after the repository.
func jobsName(jobID string) string {
	if i := strings.LastIndex(jobID, "#"); i >= 0 {
		return jobID[i+1:]
	}
	return jobID
}

// jobsBlockedText says why the run holds the lock and how to release it.
func jobsBlockedText(run jobs.Run, inspected bool) string {
	what := "its processes could not be inspected"
	if inspected {
		what = fmt.Sprintf("%d processes remain", len(run.Leftover))
		if len(run.Leftover) == 1 {
			what = "1 process remains"
		}
	}
	return what + "; `ptln jobs accept " + run.ID + "`"
}

// jobsHolderReason is the reason a slot is missed while holder keeps the job's lock.
func jobsHolderReason(holder jobs.Run) string {
	if !holder.State.Terminal() {
		return "previous run " + holder.ID + " is still running"
	}
	return "previous run " + holder.ID + " (" + holder.Label() + ") still holds the lock; release it with `ptln jobs accept " + holder.ID + "`"
}

// jobsAlertBlocked queues the phone message for a run that holds its job's lock after it ended.
// It goes through remoteQueueMessages like every mailbox message: only phones with delivery on,
// only while the jobs conversation is on, and never for a job in a data boundary. A failure here
// never changes the run, which is already saved.
func jobsAlertBlocked(run jobs.Run, repo string, inspected bool) {
	phones, err := remotePhones()
	if err != nil || len(phones) == 0 {
		return
	}
	var recipients []mailbox.Recipient
	for _, p := range phones {
		recipients = append(recipients, mailbox.Recipient{Route: p.ID, Mailbox: p.Mailbox, Enabled: p.DeliveryEnabled})
	}
	_ = remoteQueueMessages([]mailbox.Message{jobsBlockedMessage(run, repo, inspected, time.Now().UTC())}, recipients)
}

func jobsBlockedMessage(run jobs.Run, repo string, inspected bool, now time.Time) mailbox.Message {
	return mailbox.Message{
		Origin: repo,
		Alert:  pushAlertOn(alertJob), V: 1, Conversation: "jobs", ID: "blocked:" + run.ID, Rev: 1,
		At: now.Format(time.RFC3339Nano), Kind: "agent",
		Title: loopAlertCut("job "+jobsName(run.JobID)+" is blocked by run "+run.ID, 120),
		Text:  loopAlertCut(jobsBlockedText(run, inspected), 400),
	}
}
