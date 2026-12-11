package main

import "strings"

// Directly launched conversations have immutable launcher identity metadata.
// Check only this pane for each chunk, rather than probing every shell on the
// machine. Shell-backed and contractor panes still need full owner resolution.
func remoteDirectUploadIdentity(pane string) (id, target string, direct bool, err error) {
	if !remoteSessionPane.MatchString(pane) {
		return "", "", true, remotePaneRefusal(pane)
	}
	out, e := tmuxCmd("display-message", "-p", "-t", pane, "#{session_name}\t#{@ptln_key}\t#{@ptln_spec}\t#{pane_pid}\t#{pane_current_command}\t#{pane_current_path}").Output()
	if e != nil {
		return "", "", true, remotePaneRefusal(pane)
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\n"), "\t")
	if len(fields) != 6 {
		return "", "", true, remotePaneRefusal(pane)
	}
	folder := fields[5] // asked about, never part of the identity: a pane may change folder mid-upload
	out = []byte(strings.Join(fields[:5], "\t") + "\n")
	key, spec, _ := remotePaneLocalMetadata(pane)
	sp, ok := decodePaneSpec(spec)
	if !ok || declaredShell(sp.Engine) || fields[0] != tmuxSessionName {
		return "", "", false, nil
	}
	id = remoteConversationID(sp.Engine, key)
	err = remoteRequire(id, "session "+pane)
	if err == nil {
		err = remoteBoundaryRefusal("session "+pane, id, folder, sp.Dir)
	}
	return id, string(out) + key + spec, true, err
}

// Compatibility rule for uploads. Phone apps and browser clients installed before access was
// chosen per session send upload messages with no pane, and an upload names no conversation
// in any version: the file is attached later by an input request, which is checked against
// its own pane. So a message with no pane is accepted only while at least one included
// conversation or shell is open in a pane right now; a grant left in the list by something
// that has closed does not count. A message that carries a pane must pass that pane's own rule.
//
// Liveness is read from tmux when an upload begins. Its chunks follow many a second, so they
// check the list alone; the upload they continue was begun under the live rule.
func remoteLegacyUploadAccess(action string) error {
	s, err := loadSettings()
	if err != nil {
		return remoteRefusal{phone: action + " refused: phone access settings unavailable; inspect with ptln remote access", detail: action + ": " + err.Error(), temporary: true}
	}
	sessions := map[string]bool{}
	for _, id := range s.RemoteIncluded {
		if remoteAccessID.MatchString(id) && id != "terminal:new" && !strings.HasPrefix(id, "phone:") {
			sessions[id] = true
		}
	}
	refusal := remoteRefuse(action, "this client names no session for its upload and no included session is open", "an upload with no pane needs an included conversation or shell open in a pane")
	if len(sessions) == 0 {
		return refusal
	}
	if action != "upload_begin" {
		return nil
	}
	panes, _ := remoteAccessPanes()
	for _, p := range panes {
		key, spec, _ := remotePaneLocalMetadata(p.pane)
		if sp, _ := decodePaneSpec(spec); sessions[remoteConversationID(sp.Engine, key)] {
			return nil
		}
	}
	return refusal
}

func remoteUploadIdentity(pane, action string) (string, error) {
	if pane == "" {
		return "", remoteLegacyUploadAccess(action)
	}
	id, target, direct, err := remoteDirectUploadIdentity(pane)
	if direct {
		return id + "\n" + target, err
	}
	return remoteCaptureIdentity(pane)
}
