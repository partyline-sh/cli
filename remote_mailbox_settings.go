package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"partyline.sh/partyline/internal/mailbox"
	"partyline.sh/partyline/internal/remote"
)

// Called only by the authenticated route's command callback. No network here.
func remoteDeliveryCommand(route string, capable bool, m remote.Message) remote.Message {
	result := remote.Message{Type: "delivery_result", ID: m.ID, Status: "refused", Reason: "invalid delivery command"}
	if !capable {
		result.Reason = "mailbox capability required"
		return result
	}
	raw, err := json.Marshal(m.Data)
	var cmd struct {
		On           *bool  `json:"on"`
		Digest       string `json:"digest"`
		Conversation string `json:"conversation"`
	}
	if err != nil || len(raw) > 8192 || json.Unmarshal(raw, &cmd) != nil || cmd.On == nil {
		return result
	}
	if m.Type == "delivery_set" {
		digest, e := hex.DecodeString(cmd.Digest)
		if (*cmd.On || cmd.Digest != "") && (e != nil || len(digest) != 32 || strings.ToLower(cmd.Digest) != cmd.Digest) {
			return result
		}
	} else if m.Type != "delivery_mute" || cmd.Conversation == "" || len(cmd.Conversation) > 4096 || !utf8.ValidString(cmd.Conversation) {
		return result
	}
	err = withPhoneLock(func() error {
		phones, e := remotePhones()
		if e != nil {
			return e
		}
		for i := range phones {
			p := &phones[i]
			if p.ID != route {
				continue
			}
			if m.Type == "delivery_set" {
				p.Mailbox = true
				p.DeliveryEnabled = *cmd.On
				p.MailboxDigest = cmd.Digest
				if !*cmd.On {
					p.MailboxDigest = ""
				}
				p.MailboxTokenPending = true
			} else {
				if !p.Mailbox {
					return errors.New("delivery not configured")
				}
				if p.DeliveryMuted == nil {
					p.DeliveryMuted = map[string]bool{}
				}
				if *cmd.On {
					if len(p.DeliveryMuted) >= 1024 && !p.DeliveryMuted[cmd.Conversation] {
						return errors.New("mute limit")
					}
					p.DeliveryMuted[cmd.Conversation] = true
				} else {
					delete(p.DeliveryMuted, cmd.Conversation)
				}
			}
			return saveDeliveryPhones(phones)
		}
		return errors.New("unknown phone")
	})
	if err != nil {
		result.Reason = "delivery settings could not be saved"
		return result
	}
	result.Status, result.Reason = "ok", ""
	return result
}

func saveDeliveryPhones(phones []remotePhone) error {
	b, err := json.Marshal(phones)
	if err != nil {
		return err
	}
	if err = relayPrivateFile(filepath.Join(relayDir(), "phones.json"), b); err != nil {
		return err
	}
	d, err := os.Open(relayDir())
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func removeMailboxPhone(phone string) error {
	o := mailbox.NewOutbox(relayDir())
	defer o.Close()
	return o.RemovePhone(phone)
}
