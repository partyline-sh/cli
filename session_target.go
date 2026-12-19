package main

type sessionMenuTarget interface {
	ActiveLaunch() (argv []string, dir, label, key string, ok bool)
	ActiveMCPs() []string
	ActiveLaunchModel() string // the model partyline started the focused session on, "" if none
	ActiveThreadInfo() (thread string, wired bool)
	SetActiveThread(id, label string)
	SetPendingOpen(sp Spec)
	SetPendingReattach(sp Spec)
}

// LiveSession identifies an open session by its stable key and display name.
type LiveSession struct {
	Key   string
	Label string
}
