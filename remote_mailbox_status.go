package main

import (
	"fmt"
	"io"
	"sort"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

func printMailboxCollectStatus(w io.Writer) error {
	o := mailbox.NewOutbox(relayDir())
	defer o.Close()
	statuses, err := o.SendStatuses()
	if err != nil {
		return err
	}
	phones, err := remotePhones()
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, s := range statuses {
		seen[s.Phone] = true
	}
	for _, p := range phones {
		if p.Mailbox && !seen[p.ID] {
			statuses = append(statuses, mailbox.SendStatus{Phone: p.ID})
		}
	}
	sort.Slice(statuses, func(i, j int) bool { return statuses[i].Phone < statuses[j].Phone })
	for _, s := range statuses {
		fmt.Fprintf(w, "Mailbox phone %s: backlog %d parts", termSafe(s.Phone), s.Backlog)
		if s.Error != "" {
			fmt.Fprintf(w, "; last error: %s", s.Error)
		}
		n, err := o.AlertCount(s.Phone, time.Now())
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "; alerts today (UTC, attempts): %d", n)
		status, err := o.PushStatus(s.Phone)
		if err != nil {
			return err
		}
		if status != "" {
			fmt.Fprintf(w, "; last push: %s", status)
		}
		fmt.Fprintln(w)
	}
	backlog, err := o.Backlog()
	if err != nil {
		return err
	}
	failed, err := o.CollectErrors()
	if err != nil {
		return err
	}
	if backlog == 0 && failed == 0 {
		return nil
	}
	fmt.Fprintf(w, "Mailbox backlog: %d parts\n", backlog)
	if failed > 0 {
		fmt.Fprintf(w, "Mailbox last error: %d sources need retry\n", failed)
	}
	return nil
}
