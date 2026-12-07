package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

// A separate worker ensures a slow or failing push cannot hold up mailbox puts.
func watchRemotePush(ctx context.Context) {
	o := mailbox.NewOutbox(relayDir())
	defer o.Close()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sendRemotePushRound(ctx, o, time.Now())
		}
	}
}

var pushHTTP = &http.Client{
	Timeout:       5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func validPushAddress(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func sendRemotePushRound(ctx context.Context, o *mailbox.Outbox, now time.Time) {
	started := time.Now()
	phones, err := remotePhones()
	if err != nil {
		return
	}
	for _, p := range phones {
		if !p.Mailbox {
			continue
		} // legacy phones do not touch push state or locks
		// Bound each round. The per-phone rolling window is authoritative across
		// workers and restarts; no network occurs under the pairing lock.
		for i := 0; i < 60; i++ {
			if ctx.Err() != nil {
				return
			}
			at := now.Add(time.Since(started))
			var address, handle, secret string
			err := withPhoneLock(func() error {
				current, err := remotePhones()
				if err != nil {
					return err
				}
				s, err := loadSettings()
				if err != nil {
					return err
				}
				for _, phone := range current {
					if phone.ID == p.ID && phone.Mailbox && phone.DeliveryEnabled && phone.PushHandle != "" && phone.PushSecret != "" && validPushAddress(s.RemotePushAddress) {
						address, handle, secret = s.RemotePushAddress, phone.PushHandle, phone.PushSecret
						claimed, err := o.ClaimAlert(p.ID, at, func(c string) bool { return !phone.DeliveryMuted[c] })
						if !claimed {
							address = ""
						}
						return err
					}
				}
				_, err = o.ClaimAlert(p.ID, at, func(string) bool { return false })
				return err
			})
			if err != nil || address == "" {
				break
			}
			// Generic payload only. Neither conversation IDs nor message text,
			// relay credentials, phone keys or raw HTTP errors leave this worker.
			body, _ := json.Marshal(map[string]string{"handle": handle, "secret": secret})
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
			if err != nil {
				continue
			}
			req.Header.Set("Content-Type", "application/json")
			response, err := pushHTTP.Do(req)
			code := 0
			if err == nil {
				code = response.StatusCode
				response.Body.Close()
			}
			_ = o.PushResult(p.ID, code)
		}
	}
}
