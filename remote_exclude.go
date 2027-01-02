package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"partyline.sh/partyline/internal/mailbox"
)

// Compatibility aliases. exclude is remote access off and excluded is remote access ls.
// include only clears an entry of the old remote_excluded list, which nothing reads any more:
// it never turns phone access on, and the mailbox follows phone access.
func remoteExclusion(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(remoteAccessUsage)
	}
	switch args[0] {
	case "exclude":
		return remoteAccess(append([]string{"off"}, args[1:]...), out)
	case "excluded":
		return remoteAccess(append([]string{"ls"}, args[1:]...), out)
	case "include":
		if len(args) != 2 || !validRemoteAccessID(args[1]) {
			return errors.New("usage: ptln remote include <session>")
		}
		id := args[1]
		if err := updateRemoteLists(func(included, excluded []string) ([]string, []string) {
			return included, withoutID(excluded, id)
		}); err != nil {
			return err
		}
		fmt.Fprintf(out, "Old mailbox exclusion removed for %s. The mailbox now collects only for sessions with phone access: turn it on with ptln remote access on %s\n", id, id)
		return nil
	}
	return errors.New(remoteAccessUsage)
}

// The ingestion boundary keeps only included conversations before passing plaintext to the store.
// Delivery must already be opted in and mailbox negotiated for each recipient.
func remoteQueueMessages(messages []mailbox.Message, phones []mailbox.Recipient) error {
	enabled := false
	for _, p := range phones {
		enabled = enabled || (p.Enabled && p.Mailbox)
	}
	if !enabled {
		return nil
	}
	s, err := loadSettings()
	if err != nil {
		return err
	}
	var kept []mailbox.Message
	for _, m := range messages {
		if !slices.Contains(s.RemoteIncluded, m.Conversation) {
			continue
		}
		// Decided now as it will be again when sealed: text from a data boundary is not queued.
		if ok, err := remoteOriginOutside(m.Origin); err != nil {
			return err
		} else if ok {
			kept = append(kept, m)
		}
	}
	o := newRemoteOutbox()
	defer o.Close()
	return o.Queue(kept, phones, nil)
}

func remoteExcludedMain(args []string) {
	if err := remoteExclusion(args, os.Stdout); err != nil {
		fatal(err)
	}
}
