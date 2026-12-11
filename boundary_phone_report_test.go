package main

import (
	"bytes"
	"errors"
	"testing"

	"partyline.sh/partyline/internal/mailbox"
)

// `ptln boundary add` says what it did to the phone's mailbox: how many queued messages it
// removed and why, by cause; and, when the mailbox could not be decided, that nothing was
// removed and what happens instead. Nothing when there was nothing.
func TestBoundaryAddReportsWhatItRemovedFromTheMailbox(t *testing.T) {
	for _, c := range []struct {
		r    mailbox.Revoked
		err  error
		want string
	}{
		{mailbox.Revoked{}, nil, ""},
		{mailbox.Revoked{Removed: 4, InFlight: 1, NoOrigin: 2, Unanswered: 1}, nil, "Phone mailbox: 4 queued messages removed for good (2 queued by an older version of partyline, which did not record the folder its text came from: every such message, in any conversation, is removed once a boundary exists; 1 whose origin could not be answered for 10 minutes; 1 from inside a boundary, or from a conversation not turned on for the phone). 1 already sealed for sending (in flight) will still arrive.\n"},
		{mailbox.Revoked{InFlight: 2}, nil, "Phone mailbox: 0 queued messages removed for good. 2 already sealed for sending (in flight) will still arrive.\n"},
		{mailbox.Revoked{}, errors.New("settings unreadable"), "Phone mailbox: nothing queued was removed now, because it could not be checked (settings unreadable). Nothing is sealed for sending until it is decided again; a delivery whose origin stays unanswerable for 10 minutes is removed, not sent.\n"},
	} {
		var out bytes.Buffer
		boundaryReportRevoked(&out, c.r, c.err)
		if out.String() != c.want {
			t.Errorf("%+v %v:\n got %q\nwant %q", c.r, c.err, out.String(), c.want)
		}
	}
}
