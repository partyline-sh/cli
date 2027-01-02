package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func revokeRemotePhone(ctx context.Context, id string) error {
	return withPhoneLock(func() error {
		phones, err := remotePhones()
		if err != nil {
			return err
		}
		for i, p := range phones {
			if p.ID != id {
				continue
			}
			var queueErr error
			queueRevoke := func() {
				pending, e := pendingRemoteRevokes()
				queueErr = e
				if queueErr == nil {
					queueErr = savePendingRemoteRevokes(append(pending, p))
				}
			}
			// Mailbox removal must have durable retry intent before local deletion.
			if p.Mailbox {
				queueRevoke()
				if queueErr != nil {
					return queueErr
				}
			}
			if err = writePhones(append(phones[:i:i], phones[i+1:]...), "revoked", p); err != nil {
				return err
			}
			// The phone can no longer reach its terminals, but their shells would keep running
			// for the retention window. Revoking ends them now.
			if n, err := endPhoneTerminals(p.ID); err != nil {
				fmt.Fprintf(os.Stderr, "revoked; %d of its terminals ended, but: %v\n", n, err)
			}
			if !p.Mailbox {
				queueRevoke()
			}
			if err = removeMailboxPhone(p.ID); err != nil {
				return err
			}
			if queueErr != nil {
				fmt.Fprintf(os.Stderr, "revoked locally; relay not yet told: cannot record retry: %v\n", queueErr)
				return nil
			}
			c, token, err := loadRelay()
			if err != nil {
				fmt.Fprintln(os.Stderr, "revoked locally; relay not yet told, will retry")
				return nil
			} // Local revoke succeeded; watcher will retry.
			if err := flushRemoteRevokesLocked(ctx, c, token); err != nil {
				fmt.Fprintf(os.Stderr, "revoked locally; relay not yet told, will retry: %v\n", err)
			}
			return nil
		}
		return errors.New("phone not found")
	})
}

// endPhoneTerminals ends every phone terminal a revoked phone opened. A variable for tests.
var endPhoneTerminals = func(owner string) (int, error) {
	registry := phoneTerminalRegistry()
	if _, err := os.Stat(filepath.Join(registry.Root, "sessions.json")); err != nil {
		return 0, nil // this computer never opened a phone terminal
	}
	return registry.EndOwner(owner)
}

func pendingRemoteRevokes() ([]remotePhone, error) {
	var pending []remotePhone
	b, err := os.ReadFile(filepath.Join(relayDir(), "pending-revokes.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &pending); err != nil {
		// Preserve evidence of corruption before allowing new notifications.
		if backupErr := relayPrivateFile(filepath.Join(relayDir(), "pending-revokes.corrupt.json"), b); backupErr != nil {
			return nil, errors.Join(err, backupErr)
		}
		fmt.Fprintln(os.Stderr, "invalid pending revoke queue; preserved as pending-revokes.corrupt.json")
		return nil, nil
	}
	return pending, nil
}
func savePendingRemoteRevokes(pending []remotePhone) error {
	pending = append([]remotePhone(nil), pending...)
	for i := range pending {
		pending[i].PushHandle, pending[i].PushSecret = "", ""
	}
	b, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	return relayPrivateFile(filepath.Join(relayDir(), "pending-revokes.json"), append(b, '\n'))
}
func flushRemoteRevokes(ctx context.Context, c relayConfig, token string) error {
	return withPhoneLock(func() error { return flushRemoteRevokesLocked(ctx, c, token) })
}
func flushRemoteRevokesLocked(ctx context.Context, c relayConfig, token string) error {
	pending, err := pendingRemoteRevokes()
	if err != nil {
		return err
	}
	var failures []error
	for i := 0; i < len(pending); {
		p := pending[i]
		if p.RevokeRejected && !p.Mailbox {
			i++
			continue
		}
		// Also finish local revocation if the process stopped after writing intent.
		phones, err := remotePhones()
		if err != nil {
			return err
		}
		for i, phone := range phones {
			if phone.ID == p.ID {
				if err = writePhones(append(phones[:i:i], phones[i+1:]...), "revoked", phone); err != nil {
					return err
				}
				break
			}
		}
		if err = removeMailboxPhone(p.ID); err != nil {
			return err
		}
		var out map[string]any
		if err = relayPost(ctx, c.URL, "/device-revoke", map[string]string{"id": c.MachineID, "token": token, "phone": p.ID}, &out); err != nil {
			var status *relayHTTPError
			if !p.Mailbox && errors.As(err, &status) && (status.Status == 400 || status.Status == 404 || status.Status == 422) {
				pending[i].RevokeRejected = true
				if saveErr := savePendingRemoteRevokes(pending); saveErr != nil {
					return saveErr
				}
			}
			failures = append(failures, err)
			i++
			continue
		}
		pending = append(pending[:i:i], pending[i+1:]...)
		if err = savePendingRemoteRevokes(pending); err != nil {
			return err
		}
	}
	return errors.Join(failures...)
}
