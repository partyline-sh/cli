package main

import (
	"context"
	"errors"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

// One worker for this machine's configured relay. The collection tick never
// calls HTTP or waits for this worker. Retry state need not survive restart:
// durable ciphertext and token registration intent do.
func watchMailboxSend(ctx context.Context) {
	go watchRemotePush(ctx)
	o := mailbox.NewOutbox(relayDir())
	defer o.Close()
	attempt := 0
	for ctx.Err() == nil {
		c, token, err := loadRelay()
		if err == nil {
			err = sendMailboxRound(ctx, c, token, o)
		}
		delay := time.Second
		if err != nil {
			delay = relayBackoff(attempt)
			attempt++
		} else {
			attempt = 0
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func sendMailboxRound(ctx context.Context, c relayConfig, token string, o *mailbox.Outbox) error {
	phones, err := remotePhones()
	if err != nil {
		return err
	}
	pending, err := pendingRemoteRevokes()
	if err != nil {
		return err
	}
	active := false
	for _, p := range append(append([]remotePhone{}, phones...), pending...) {
		active = active || p.Mailbox
	}
	if !active {
		return nil
	}
	// Revocation includes mailbox deletion at both relay implementations.
	var failures []error
	if err := flushRemoteRevokes(ctx, c, token); err != nil {
		failures = append(failures, err)
	}
	phones, err = remotePhones()
	if err != nil {
		return err
	}
	for _, p := range phones {
		if !p.Mailbox {
			continue
		}
		err := sendMailboxPhone(ctx, c, token, p, o)
		// A concurrent revoke must not recreate its status row.
		statusErr := withPhoneLock(func() error {
			current, e := remotePhones()
			if e != nil {
				return e
			}
			for _, phone := range current {
				if phone.ID == p.ID {
					return o.SendError(p.ID, err != nil)
				}
			}
			return o.RemovePhone(p.ID)
		})
		failures = append(failures, err, statusErr)
	}
	return errors.Join(failures...)
}

func sendMailboxPhone(ctx context.Context, c relayConfig, token string, p remotePhone, o *mailbox.Outbox) error {
	if p.MailboxTokenPending {
		var out struct {
			OK bool `json:"ok"`
		}
		if err := relayPost(ctx, c.URL, "/mailbox/token", map[string]string{
			"id": c.MachineID, "token": token, "phone": p.ID, "digest": p.MailboxDigest,
		}, &out); err != nil {
			return err
		}
		if !out.OK {
			return errors.New("mailbox: token registration refused")
		}
		if err := withPhoneLock(func() error {
			phones, err := remotePhones()
			if err != nil {
				return err
			}
			for i := range phones {
				if phones[i].ID == p.ID && phones[i].MailboxDigest == p.MailboxDigest {
					phones[i].MailboxTokenPending = false
					return saveDeliveryPhones(phones)
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	var batch []mailbox.Envelope
	err := withPhoneLock(func() error {
		phones, err := remotePhones()
		if err != nil {
			return err
		}
		for _, current := range phones {
			if current.ID != p.ID {
				continue
			}
			// A delivery change during token HTTP takes effect before sealing.
			if !current.Mailbox || !current.DeliveryEnabled || current.MailboxTokenPending {
				return nil
			}
			key, err := pairStatic()
			if err != nil {
				return err
			}
			batch, err = o.Batch(c.MachineID, current.ID, key, current.Static)
			return err
		}
		return nil
	})
	if err != nil || len(batch) == 0 {
		return err
	}
	type envelope struct {
		Seq  uint64 `json:"seq"`
		Data []byte `json:"data"`
	}
	rows := make([]envelope, 0, len(batch))
	for _, e := range batch {
		// Both current relays accept exact JSON integers through 2^53-1.
		// Refuse locally rather than round or discard an allocated number.
		if e.Sequence > 9007199254740991 {
			return errors.New("mailbox: relay sequence limit")
		}
		rows = append(rows, envelope{e.Sequence, e.Ciphertext})
	}
	var out struct {
		High uint64 `json:"high"`
	}
	if err = relayPost(ctx, c.URL, "/mailbox/put", map[string]any{
		"id": c.MachineID, "token": token, "phone": p.ID, "envelopes": rows,
	}, &out); err != nil {
		return err
	}
	if out.High < batch[len(batch)-1].Sequence {
		return errors.New("mailbox: incomplete acceptance")
	}
	for _, e := range batch {
		if err = o.Accept(p.ID, e.Sequence); err != nil {
			return err
		}
	}
	return nil
}
