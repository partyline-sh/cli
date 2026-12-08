package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"partyline.sh/partyline/internal/remote"
)

type remotePhone struct {
	PushHandle          string            `json:"pushHandle,omitempty"`
	PushSecret          string            `json:"pushSecret,omitempty"`
	MailboxDigest       string            `json:"mailboxDigest,omitempty"`
	MailboxTokenPending bool              `json:"mailboxTokenPending,omitempty"`
	DeliveryMuted       map[string]bool   `json:"deliveryMuted,omitempty"`
	Mailbox             bool              `json:"mailbox,omitempty"`
	DeliveryEnabled     bool              `json:"deliveryEnabled,omitempty"`
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Static              []byte            `json:"static"`
	Credential          remote.Credential `json:"credential"`
	Fingerprint         string            `json:"fingerprint"`
	TokenHash           string            `json:"tokenHash"`
	PairedAt            time.Time         `json:"pairedAt"`
	RevokeRejected      bool              `json:"revokeRejected,omitempty"`
	LastSeen            *time.Time        `json:"lastSeen"`
}

// phonePairCode is the four digits the phone and the pairing popup both show for a phone's key, for
// the person to compare before pressing Enter on the machine (nothing is typed). Both sides work it out from the key the
// handshake carried, so a relay that swapped the key would show a different code.
func phonePairCode(key []byte) string {
	sum := sha256.Sum256(key)
	return fmt.Sprintf("%04d", binary.BigEndian.Uint32(sum[16:20])%10000)
}

func phoneFingerprint(key []byte) string {
	sum := sha256.Sum256(key)
	s := hex.EncodeToString(sum[:16])
	groups := make([]string, 8)
	for i := range groups {
		groups[i] = s[i*4 : i*4+4]
	}
	return strings.Join(groups, " ")
}
func remotePhones() ([]remotePhone, error) {
	var phones []remotePhone
	b, err := os.ReadFile(filepath.Join(relayDir(), "phones.json"))
	if os.IsNotExist(err) {
		return phones, nil
	}
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal(b, &phones)
	return phones, err
}
func withPhoneLock(do func() error) error {
	f, err := os.OpenFile(filepath.Join(relayDir(), "phones.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return do()
}

// Append the audit entry before replacing the phone projection. Ordinary write
// failures restore the previous journal length; callers hold phones.lock.
func writePhones(phones []remotePhone, action string, p remotePhone) (err error) {
	b, err := json.MarshalIndent(phones, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(relayDir(), "events.jsonl")
	_, statErr := os.Stat(path)
	created := os.IsNotExist(statErr)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = f.Chmod(0600); err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			rollback := f.Truncate(info.Size())
			if rollback == nil {
				rollback = f.Sync()
			}
			if created && rollback == nil {
				rollback = os.Remove(path)
			}
			err = errors.Join(err, rollback)
		}
	}()
	p.PushHandle, p.PushSecret = "", "" // secrets never enter the audit journal
	err = json.NewEncoder(f).Encode(struct {
		At     time.Time   `json:"at"`
		Action string      `json:"action"`
		Phone  remotePhone `json:"phone"`
		Method string      `json:"method"`
	}{time.Now().UTC(), action, p, gateConfirmMethod})
	if err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return relayPrivateFile(filepath.Join(relayDir(), "phones.json"), append(b, '\n'))
}
func approveRemotePhone(ctx context.Context, c relayConfig, token string, p remotePhone) (string, error) {
	var deviceToken string
	err := withPhoneLock(func() error {
		phones, err := remotePhones()
		if err != nil {
			return err
		}
		for _, old := range phones {
			if old.ID == p.ID || string(old.Static) == string(p.Static) {
				return errors.New("phone already paired")
			}
		}
		drop := func(cause error) error {
			var out map[string]any
			rollback := relayPost(context.WithoutCancel(ctx), c.URL, "/device-revoke", map[string]string{"id": c.MachineID, "token": token, "phone": p.ID}, &out)
			return errors.Join(cause, rollback)
		}
		var issued struct {
			Token string `json:"token"`
		}
		if err = relayPost(ctx, c.URL, "/device-token", map[string]string{"id": c.MachineID, "token": token, "phone": p.ID}, &issued); err != nil {
			// The response can be lost after the relay commits issuance.
			return drop(err)
		}
		if err = ctx.Err(); err != nil {
			return drop(err)
		}
		raw, err := hex.DecodeString(issued.Token)
		if err != nil || len(raw) != 32 {
			return drop(errors.New("invalid device token"))
		}
		digest := sha256.Sum256([]byte(issued.Token))
		p.TokenHash = hex.EncodeToString(digest[:])
		p.PairedAt = time.Now().UTC()
		if err = writePhones(append(phones, p), "paired", p); err != nil {
			return drop(err)
		}
		deviceToken = issued.Token
		return nil
	})
	return deviceToken, err
}
func printRemotePhones() error {
	pending, err := pendingRemoteRevokes()
	if err != nil {
		return err
	}
	for _, p := range pending {
		status := "revoked, relay not yet told"
		if p.RevokeRejected {
			status += " (relay rejected revoke; manual retry required)"
		}
		fmt.Printf("%s  %s  %s\n", p.ID, termSafe(p.Name), status)
	}
	phones, err := remotePhones()
	if err != nil {
		return err
	}
	for _, p := range phones {
		last := "never"
		if p.LastSeen != nil {
			last = p.LastSeen.Format(time.RFC3339)
		}
		fmt.Printf("%s  %s  %s  paired %s  last seen %s\n", p.ID, termSafe(p.Name), p.Fingerprint, p.PairedAt.Format(time.RFC3339), last)
	}
	return nil
}
