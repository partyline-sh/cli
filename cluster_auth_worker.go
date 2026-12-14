package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"

	"partyline.sh/partyline/internal/cluster"
)

const accountKeyContext = "partyline/worker-accounts/v1/"

type accountCommand struct {
	accountRequest
	Expires int64 `json:"expires"`
}
type accountResponse struct {
	accountChallenge
	Accounts []accountHealth `json:"accounts,omitempty"`
}
type workerAccounts struct {
	private *ecdh.PrivateKey
	id      string
	manager accountManager
	used    map[[32]byte]int64
}

func accountCipher(private *ecdh.PrivateKey, public []byte, worker string) (cipher.AEAD, error) {
	key, err := ecdh.P256().NewPublicKey(public)
	if err != nil {
		return nil, err
	}
	shared, err := private.ECDH(key)
	if err != nil {
		return nil, err
	}
	raw, err := hkdf.Key(sha256.New, shared, nil, accountKeyContext+worker, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func (s *workerAccounts) handle(ctx context.Context, message accountMessage) (*accountMessage, error) {
	if !validAccountBox(message.Box) || len(message.Owner) != 64 || message.ID == "" {
		return nil, errors.New("invalid envelope")
	}
	gcm, err := accountCipher(s.private, message.Box.Public, s.id)
	if err != nil {
		return nil, err
	}
	body, err := gcm.Open(nil, message.Box.Nonce, message.Box.Data, []byte("request"))
	if err != nil {
		return nil, err
	}
	fingerprint := sha256.Sum256(message.Box.Public) // one ephemeral browser key per command
	now := time.Now().Unix()
	for key, expiry := range s.used {
		if expiry < now {
			delete(s.used, key)
		}
	}
	var a accountCommand
	reply := accountResponse{}
	if _, replay := s.used[fingerprint]; replay || json.Unmarshal(body, &a) != nil || a.Expires < now || a.Expires > now+90 || len(s.used) >= 2048 {
		reply.accountChallenge = accountChallenge{State: "failed", Detail: "Account request expired or already used."}
	} else {
		s.used[fingerprint] = a.Expires
		if a.Action == "health" {
			reply.Accounts = s.manager.health(ctx, true)
		} else {
			reply.accountChallenge, _ = s.manager.apply(a.accountRequest, message.Owner)
		}
	}
	encoded, err := json.Marshal(reply)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return &accountMessage{ID: message.ID, Box: accountBox{Nonce: nonce, Data: gcm.Seal(nil, nonce, encoded, []byte("reply"))}}, nil
}

func (n clusterNode) workerAccountLoop(ctx context.Context, c clusterConfig) {
	var service *workerAccounts
	defer func() {
		if service != nil {
			service.manager.close()
		}
	}()
	var reply *accountMessage
	for ctx.Err() == nil {
		delay := 3 * time.Second
		if !n.accountsAllowed(c) {
			if service != nil {
				service.manager.close()
				service = nil
				reply = nil
			}
		} else {
			if service == nil {
				private, err := ecdh.P256().GenerateKey(rand.Reader)
				if err != nil {
					return
				}
				service = &workerAccounts{private: private, id: cluster.Fingerprint(c.Token), used: map[[32]byte]int64{}}
			}
			var msg accountMessage
			err := clusterCall(ctx, c, "/accounts/poll", accountPoll{service.private.PublicKey().Bytes(), reply}, &msg)
			if err == nil {
				delay = 0
				reply = nil
				if msg.ID != "" && ctx.Err() == nil && n.accountsAllowed(c) {
					reply, _ = service.handle(ctx, msg)
				}
			} else if errors.Is(err, cluster.ErrDenied) {
				service.manager.close()
				service = nil
				reply = nil
			}
		}
		if delay > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
		}
	}
}
