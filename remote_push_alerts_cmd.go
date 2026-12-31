package main

import (
	"errors"
	"fmt"
	"io"
	"os"
)

const remoteAlertsUsage = "usage: ptln remote alerts | alerts on <kind>... | alerts off <kind>..."

// remoteAlerts is `ptln remote alerts`: list the kinds, or turn some on or off. args starts
// after "alerts".
func remoteAlerts(args []string, out io.Writer) error {
	var on map[string]bool
	switch {
	case len(args) == 0:
		s, err := loadSettings()
		if err != nil {
			return err
		}
		on = pushAlertKinds(s.RemotePushAlerts)
	case len(args) >= 2 && (args[0] == "on" || args[0] == "off"):
		// Every kind is checked before anything is written: one unknown kind changes nothing.
		for _, kind := range args[1:] {
			if !pushAlertKnown(kind) {
				return fmt.Errorf("unknown alert kind %q: use %s", kind, pushAlertNames())
			}
		}
		var err error
		on, err = updatePushAlerts(func(on map[string]bool) {
			for _, kind := range args[1:] {
				on[kind] = args[0] == "on"
			}
		})
		if err != nil {
			return err
		}
	default:
		return errors.New(remoteAlertsUsage)
	}
	for _, known := range pushAlertList {
		state := "off"
		if on[known.Kind] {
			state = "on"
		}
		fmt.Fprintf(out, "%-9s %-4s %s\n", known.Kind, state, known.What)
	}
	return nil
}

func remoteAlertsMain(args []string) {
	if err := remoteAlerts(args, os.Stdout); err != nil {
		fatal(err)
	}
}
