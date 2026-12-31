package main

// The chat room and a data boundary. The room is one shared conversation, so what a session in
// a boundary posted, before its repository became one, sits in the same log as everything else.
// From the moment the boundary is declared such a message goes to nobody but the person:
//
//	other sessions   unread delivery (read, listen, the Stop hook, the waker) and
//	                 `ptln chat history` read the room through chatForOthers
//	the phone        the live replay reads it through chatForOthers; the mailbox gives each chat
//	                 delivery its sender's folder as origin (chatOrigin), which is decided when it
//	                 is collected and again when it is sealed (remoteDeliveryIncluded)
//
// The person's own view of the room on the computer reads the log as it is.
//
// A message records the folder its sender worked in when it was posted (chatMessage.Dir). One
// that does not (posted by an older Partyline, or a scheduler's note about a job) has a sender
// that cannot be told, and is withheld while any boundary is declared.

// chatOrigin is where a message's text came from: remoteOriginPerson for what the person wrote
// and for the room's own notices, the sender's folder for a session, "" when that is not known.
func chatOrigin(m chatMessage) string {
	switch {
	case m.JobRunID != "":
		return "" // a job's summary: its repository is not recorded on the note
	case m.From == "you", m.From == "partyline" && m.Note:
		return remoteOriginPerson
	}
	if chatSenderInBoundary(m) { // its sender's session is in a boundary, whatever m.Dir says
		return chatRecordedFolder(m.From)
	}
	return m.Dir
}

// chatWithheld decides for one read of the room, asking once for each folder. A reaction is
// withheld with the message it reacts to: its text names that message's sender.
type chatWithheld struct {
	origins map[string]bool
	seqs    map[int]bool // messages decided in this read, by number: true when withheld
	log     []chatMessage
	read    bool
}

func newChatWithheld() *chatWithheld {
	return &chatWithheld{origins: map[string]bool{}, seqs: map[int]bool{}}
}

func (w *chatWithheld) message(m chatMessage) bool {
	out := w.origin(m)
	if m.ReactionTo > 0 {
		out = w.reactedTo(m.ReactionTo)
	}
	w.seqs[m.Seq] = out
	return out
}

func (w *chatWithheld) origin(m chatMessage) bool {
	origin := chatOrigin(m)
	if origin == remoteOriginPerson {
		return false
	}
	out, asked := w.origins[origin]
	if !asked {
		if origin == "" {
			out = boundariesDeclared()
		} else {
			b, err := boundaryForCached(origin)
			out = b != nil || err != nil // unknown is withheld
		}
		w.origins[origin] = out
	}
	return out
}

// reactedTo: the message numbered seq is withheld. One not met earlier in this read is looked up
// in the log; one that is not there is withheld while any boundary is declared.
func (w *chatWithheld) reactedTo(seq int) bool {
	if out, decided := w.seqs[seq]; decided {
		return out
	}
	if !w.read {
		w.log, w.read = readChat(), true
	}
	for _, t := range w.log {
		if t.Seq == seq {
			return w.message(t)
		}
	}
	return boundariesDeclared()
}

// chatReactionOrigin is the origin of a reaction for the phone's mailbox: the origin of the
// message it reacts to, "" (unknown) when that message is not in the log.
func chatReactionOrigin(seq int) string {
	for _, t := range readChat() {
		if t.Seq == seq && t.ReactionTo == 0 {
			return chatOrigin(t)
		}
	}
	return ""
}

// chatForOthers is the room as anyone but the person may read it: without the messages of a
// session in a data boundary, and without the folder each message records.
func chatForOthers(msgs []chatMessage) []chatMessage {
	out, withheld := make([]chatMessage, 0, len(msgs)), newChatWithheld()
	for _, m := range msgs {
		if withheld.message(m) {
			continue
		}
		m.Dir = ""
		out = append(out, m)
	}
	return out
}

// chatSenderDir is the folder the calling session is recorded as posting from: the one partyline
// recorded for the session, else its pane's, else, with no record, this process's own.
func chatSenderDir() string {
	if dirs := chatSelfDirs(); len(dirs) > 0 {
		return dirs[len(dirs)-1]
	}
	return ""
}
