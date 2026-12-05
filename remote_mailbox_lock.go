package main

import (
	"os"
	"path/filepath"
	"syscall"
)

// Pair/revoke may hold phones.lock during HTTP. Skip this collection tick
// instead of waiting for that network operation. Its source cursor stays put.
func withMailboxCollectLock(do func() error) error {
	if _, err := os.Stat(relayDir()); os.IsNotExist(err) {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(relayDir(), "phones.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if err == syscall.EWOULDBLOCK {
			return nil
		}
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return do()
}
