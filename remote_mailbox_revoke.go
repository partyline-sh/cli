package main

import (
	"fmt"
	"io"

	"partyline.sh/partyline/internal/mailbox"
)

// newRemoteOutbox is the phone mailbox's outbox with the access decision attached: every
// delivery is decided again when it is sealed, so nothing the person turned off is sealed for
// sending, whichever process queued it.
func newRemoteOutbox() *mailbox.Outbox {
	o := mailbox.NewOutbox(relayDir())
	o.Included = remoteDeliveryIncluded // the list, and the data boundary its text came from
	o.Unanswered = func(conversation string) {
		remoteSessionLog("mailbox", fmt.Errorf("a queued delivery of %s was removed, not sent: whether its text came from a data boundary could not be answered for %d minutes", conversation, int(mailbox.UnansweredFor.Minutes())))
	}
	return o
}

// remoteRevokeQueued removes every queued delivery that is not yet sealed and whose conversation
// is not included, or whose text came from a data boundary, without leaving a gap in any phone's
// numbering. It is the one function for this: `ptln remote access off` calls it, the mailbox
// watcher calls it when it starts (which covers an upgrade, where nothing is included yet), and
// `ptln boundary add` calls it when a repository becomes a boundary.
func remoteRevokeQueued() (mailbox.Revoked, error) {
	o := newRemoteOutbox()
	defer o.Close()
	return o.Revoke()
}

// remoteReportRevoked says what turning access off did to the mailbox, in the words the docs use.
func remoteReportRevoked(out io.Writer) error {
	r, err := remoteRevokeQueued()
	if err != nil {
		return fmt.Errorf("phone access is off, but queued mailbox deliveries could not be removed: %w", err)
	}
	if r.Removed == 0 && r.InFlight == 0 {
		return nil
	}
	fmt.Fprintf(out, "Mailbox: %d queued %s removed for good; turning access back on delivers only what is collected from then on. %d already sealed for sending (in flight) will still arrive.\n", r.Removed, plural(r.Removed, "delivery", "deliveries"), r.InFlight)
	return nil
}
