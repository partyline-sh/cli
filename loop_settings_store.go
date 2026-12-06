package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Serialize read/modify/write operations across CLI processes. A stale settings
// popup must not remove exclusions saved after it opened.
func withSettingsLock(do func() error) error {
	if err := os.MkdirAll(stateDir(), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(stateDir(), "settings.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = f.Chmod(0600); err != nil {
		return err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return do()
}

func saveSettings(s loopSettings) error {
	return withSettingsLock(func() error {
		current, err := loadSettings()
		if err != nil {
			return err
		}
		s.RemoteExcluded = current.RemoteExcluded
		s.RemotePushAddress = current.RemotePushAddress
		s.UsagePrices = current.UsagePrices // edited in the file, never by a settings screen: kept as written
		return writeSettings(s)
	})
}

func updateRemoteExclusions(update func([]string) []string) error {
	return withSettingsLock(func() error {
		s, err := loadSettings()
		if err != nil {
			return err
		}
		s.RemoteExcluded = update(s.RemoteExcluded)
		return writeSettings(s)
	})
}

func writeSettings(s loopSettings) error {
	if s.RemotePushAddress != "" && !validPushAddress(s.RemotePushAddress) {
		return fmt.Errorf("remote_push_address must be an HTTPS address without credentials, query or fragment")
	}

	if err := s.validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir(), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	if err := os.Chmod(stateDir(), 0700); err != nil {
		return err
	}
	if err := relayPrivateFile(settingsPath(), append(b, '\n')); err != nil {
		return err
	}
	d, err := os.Open(stateDir())
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
