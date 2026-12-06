package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"partyline.sh/partyline/internal/mailbox"
)

// Exclusions use permanent conversation IDs (engine:session-id, or chat), never
// pane names that can later refer to another conversation.
func remoteExclusion(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: ptln remote exclude <session> | include <session> | excluded")
	}
	command := args[0]
	if (command == "excluded" && len(args) != 1) || (command != "excluded" && len(args) != 2) {
		return errors.New("usage: ptln remote exclude <session> | include <session> | excluded")
	}
	s, err := loadSettings()
	if err != nil {
		return err
	}
	if command == "excluded" {
		ids := append([]string(nil), s.RemoteExcluded...)
		sort.Strings(ids)
		for _, id := range ids {
			fmt.Fprintln(out, id)
		}
		return nil
	}
	id := args[1]
	if !utf8.ValidString(id) || len(id) > 4096 || strings.TrimSpace(id) != id || strings.ContainsAny(id, "\r\n\x00\x1b") || (id != "chat" && !strings.HasPrefix(id, "claude:") && !strings.HasPrefix(id, "codex:")) || strings.HasSuffix(id, ":") {
		return errors.New("session must be chat, claude:<session-id> or codex:<session-id>")
	}
	if command != "exclude" && command != "include" {
		return errors.New("unknown exclusion command")
	}
	return updateRemoteExclusions(func(current []string) []string {
		var ids []string
		for _, old := range current {
			if old != id {
				ids = append(ids, old)
			}
		}
		if command == "exclude" {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		return ids
	})
}

// The ingestion boundary reads exclusions before passing plaintext to the store.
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
	o := mailbox.NewOutbox(relayDir())
	defer o.Close()
	return o.Queue(messages, phones, s.RemoteExcluded)
}

func remoteExcludedMain(args []string) {
	if err := remoteExclusion(args, os.Stdout); err != nil {
		fatal(err)
	}
}
