package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
)

// updateRemoteLists changes remote_included and remote_excluded and nothing else. It edits the
// two keys in the file as it stands instead of going through writeSettings, which validates
// every setting: an unrelated setting that is invalid today (a builder that was removed, a
// missing quality file) must never stop a person turning phone access off.
func updateRemoteLists(update func(included, excluded []string) ([]string, []string)) error {
	return withSettingsLock(func() error {
		file := map[string]json.RawMessage{}
		b, err := os.ReadFile(settingsPath())
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil {
			if err := json.Unmarshal(b, &file); err != nil {
				return fmt.Errorf("%s: %v", settingsPath(), err)
			}
		}
		var included, excluded []string
		_ = json.Unmarshal(file["remote_included"], &included)
		_ = json.Unmarshal(file["remote_excluded"], &excluded)
		was := [2][]string{slices.Clone(included), slices.Clone(excluded)}
		included, excluded = update(included, excluded)
		sort.Strings(included)
		sort.Strings(excluded)
		if slices.Equal(was[0], included) && slices.Equal(was[1], excluded) {
			return nil // nothing changed: the file is not rewritten
		}
		for key, ids := range map[string][]string{"remote_included": included, "remote_excluded": excluded} {
			if len(ids) == 0 {
				delete(file, key)
				continue
			}
			file[key], _ = json.Marshal(ids)
		}
		if err := os.MkdirAll(stateDir(), 0o700); err != nil {
			return err
		}
		if err := os.Chmod(stateDir(), 0700); err != nil {
			return err
		}
		out, _ := json.MarshalIndent(file, "", "  ")
		return relayPrivateFile(settingsPath(), append(out, '\n'))
	})
}

func updateRemoteInclusions(update func([]string) []string) error {
	return updateRemoteLists(func(included, excluded []string) ([]string, []string) {
		return update(included), excluded
	})
}

// withoutID is ids without id; withID is ids with id exactly once.
func withoutID(ids []string, id string) []string {
	out := []string{}
	for _, old := range ids {
		if old != id {
			out = append(out, old)
		}
	}
	return out
}
func withID(ids []string, id string) []string { return append(withoutID(ids, id), id) }
