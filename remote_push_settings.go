package main

import (
	"encoding/json"
	"errors"
	"unicode"

	"partyline.sh/partyline/internal/remote"
)

func remotePushCommand(route string, capable bool, m remote.Message) remote.Message {
	result := remote.Message{Type: "push_result", ID: m.ID, Status: "refused", Reason: "invalid push command"}
	if !capable {
		result.Reason = "mailbox capability required"
		return result
	}
	var cmd struct {
		Handle string `json:"handle"`
		Secret string `json:"secret"`
	}
	if m.Type == "push_set" {
		raw, err := json.Marshal(m.Data)
		if err != nil || len(raw) > 4096 || json.Unmarshal(raw, &cmd) != nil || !validPushCredential(cmd.Handle, 512) || !validPushCredential(cmd.Secret, 1024) || (cmd.Handle == "") != (cmd.Secret == "") {
			return result
		}
	} else if m.Type != "push_info" {
		return result
	}
	err := withPhoneLock(func() error {
		phones, err := remotePhones()
		if err != nil {
			return err
		}
		for i := range phones {
			if phones[i].ID != route {
				continue
			}
			if m.Type == "push_info" {
				s, err := loadSettings()
				if err != nil {
					return err
				}
				address := ""
				if validPushAddress(s.RemotePushAddress) {
					address = s.RemotePushAddress
				}
				result.Data = map[string]string{"address": address}
				return nil
			}
			phones[i].PushHandle, phones[i].PushSecret = cmd.Handle, cmd.Secret
			return saveDeliveryPhones(phones)
		}
		return errors.New("unknown phone")
	})
	if err != nil {
		result.Reason = "push settings unavailable"
		return result
	}
	result.Status, result.Reason = "ok", ""
	return result
}

func validPushCredential(s string, max int) bool {
	if len(s) > max {
		return false
	}
	for _, r := range s {
		if r > unicode.MaxASCII || r <= ' ' || r == 127 {
			return false
		}
	}
	return true
}
