package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/remote"
)

func TestPhoneAccessIsOffUntilChosen(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Fatal("phone access gate requires tmux:", err)
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Fatal("phone access gate requires python3 stand-ins:", err)
	}
	t.Run("included dispatch", TestPhoneIncludedRequestDispatch)
	t.Run("included terminal dispatch", TestPhoneIncludedPTYDispatch)
	t.Run("included submit dispatch", TestPhoneIncludedSubmitDispatch)
	t.Run("included jobs dispatch", TestPhoneIncludedJobsDispatch)
	// The included half of the request table: every type was sent through the channel with a
	// valid request and answered ok by the tests above.
	for _, kind := range phoneRequestTypes {
		if !phoneWireSucceeded[kind] && kind != "term_ack" { // a valid ack is silent
			t.Error("no included request of type", kind, "succeeded through the channel")
		}
	}
	t.Run("window inheritance", TestPhoneUpgradeWindowTagsCannotAuthorizeSibling)
	t.Run("contractor pane binding", TestPhoneContractorCaptureRequiresExactSavedPane)
	t.Run("detected shell screen", TestPhoneDetectedScreenRequiresShellChoice)
	t.Run("capture refusal channel", TestPhoneCaptureRefusalAfterSubscriptionIsReported)
	t.Run("legacy upload", TestPhoneUploadWithoutPaneFollowsIncludedSessions)
	t.Run("refusal causes", TestPhoneRefusalNamesItsRuleOnce)
	t.Run("live cursor movement", TestPhoneLiveCursorMoveRetainsLease)
	t.Run("capture probes", TestPhoneCaptureProbesOncePerSide)
	t.Run("watcher shared directory", TestPhoneWatcherSharedDirectoryCannotLabelToolOwner)
	t.Run("local shell identity", TestPhoneLocalShellAccessIdentity)
	t.Run("detected duplicate", TestPhoneDetectedDuplicateRefusesBeforeLaunch)
	t.Run("contractor terminal owner", TestPhoneContractorRejectsTerminalOwner)
	t.Run("temporary policy evidence", TestPhoneTemporaryPolicyEvidence)
	t.Run("empty inclusion", TestPhoneSnapshotRejectsEmptyInclusion)
	t.Run("watcher sample owner", TestPhoneWatcherSummaryNeedsItsOwner)
	t.Run("mailbox policy and retry", TestPhoneAccessPreservesMailboxPolicyAndRetry)
	t.Run("ambiguity refusal", TestPhoneSessionOpenPreservesAmbiguityRefusal)
	t.Run("review ownership", TestPhoneReviewOwnershipRefusals)
	t.Run("review argv", TestPhoneReviewArgumentEvidence)
	t.Run("review settings", TestPhoneReviewSettingsTransaction)
	t.Run("review subscriptions", TestPhoneReviewSubscriptionRefusals)
	t.Run("known conversation history", TestPhoneHistoryForKnownConversation)
	t.Run("snapshot probe count", TestPhoneSnapshotChecksShellIdentityAroundActivity)
	t.Run("rate limit before inspection", TestPhoneRateLimitPrecedesProcessInspection)
	t.Run("watcher activity kept", TestPhoneWatcherActivityKeptForIncludedSession)
	t.Run("upgrade and commands", testPhoneAccessUpgrade)
	t.Run("every request", testPhoneAccessRequests)
	t.Run("snapshots and encrypted channel", testPhoneAccessSnapshots)
	t.Run("resume and creation", testPhoneAccessCreation)
	t.Run("new phone terminal", TestEncryptedPhonePTYBypassesSnapshotTick)
	t.Run("included operations", testPhoneAccessIncludedOperations)
	t.Run("included channel payloads", TestPhoneIncludedTerminalChannelPayloads)
	t.Run("fresh identity", TestPhoneAccessFreshIdentityAcrossCapture)
	t.Run("native id", TestPhoneAccessRequiresProcessNativeID)
	t.Run("upload binding and request reuse", TestPhoneAccessUploadIdentityAndCache)
	t.Run("creation opt in", TestPhoneAccessShellCreationNeedsComputerGrant)
	t.Run("concurrent agents", TestPhoneConcurrentAgentsCannotBorrowVisibleHistory)
	t.Run("engine qualified panes", TestPhoneSessionKeysAreEngineQualified)
}
func testPhoneAccessUpgrade(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-access-upgrade-unused")
	if err := os.MkdirAll(stateDir(), 0700); err != nil {
		t.Fatal(err)
	}
	original := []byte("{\"remote_excluded\":[\"codex:old\"],\"ask_me\":true}\n")
	if err := os.WriteFile(settingsPath(), original, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := loadSettings()
	if err != nil || len(s.RemoteIncluded) != 0 {
		t.Fatal(s, err)
	}
	saveLauncherCache([]aiSession{{Tool: "codex", ID: "old"}, {Tool: "claude", ID: "saved"}})
	var out bytes.Buffer
	if err := remoteAccess(nil, &out); err != nil {
		t.Fatal(err)
	}
	const shell = " (whole account, every paired phone)"
	want := "off\tswitch\t-\t-\t-\tchat\noff\tconversation\t-\t-\tclosed\tclaude:saved\noff\tconversation\t-\t-\tclosed\tcodex:old\noff\tswitch\t-\t-\t-\tjobs\noff\tswitch\t-\t-\t-\tloops\n" +
		"off\tshell creation" + shell + "\t-\t-\t-\tphone:new\noff\tshell creation" + shell + "\t-\t-\t-\tterminal:new\n"
	if out.String() != want {
		t.Fatalf("ls: %q", out.String())
	}
	got, _ := os.ReadFile(settingsPath())
	if !bytes.Equal(got, original) {
		t.Fatal("read rewrote upgrade settings")
	}
	for _, args := range [][]string{{"on", "codex:old"}, {"on", "chat"}, {"off", "codex:old"}, {"off", "chat"}} {
		out.Reset()
		if err := remoteAccess(args, &out); err != nil {
			t.Fatal(err)
		}
		if want := "Phone access " + args[0] + " for " + args[1] + ".\n"; out.String() != want {
			t.Fatal(out.String(), want)
		}
		s, _ := loadSettings()
		if !s.AskMe {
			t.Fatal("lost unrelated setting")
		}
	}
	s, _ = loadSettings()
	if len(s.RemoteIncluded) != 0 {
		t.Fatal(s)
	}

}

// phoneRequestTypes is every phone request that names something to read or change.
var phoneRequestTypes = strings.Fields("input input_submit session_open session_close terminal_close terminal_history resize live_open live_input live_close live_ping transcript_cursor transcript_page upload_begin upload_chunk upload_finish upload_cancel chat_send chat_limit chat_cursor loop_detail loop_prepare loop_action jobs_detail shell_open term_open term_input term_ack term_resize term_detach term_close")

// The refused half of the table. It runs twice: with nothing included, and with ANOTHER session
// included while every request is aimed at the one that is not, so a check that had degraded to
// "something is included" would let these through.
func testPhoneAccessRequests(t *testing.T) {
	tmuxTestServer(t, "ptln-test-access-requests")
	chosen := openTagged(t, Spec{Key: "chosen", Label: "public title", Engine: "codex", Argv: []string{"sleep", "60"}})
	pane := openTagged(t, Spec{Key: "hidden", Label: "hidden-title", Engine: "claude", Argv: []string{"sleep", "60"}})
	if out, err := tmuxCmd("respawn-pane", "-k", "-t", pane, "sh", "-c", "echo hidden-screen; cat").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	_, route := remoteInputFixture(t)
	for state, included := range map[string][]string{"nothing included": nil, "another session included": {"codex:chosen", "phone:other"}} {
		if err := updateRemoteInclusions(func([]string) []string { return included }); err != nil {
			t.Fatal(err)
		}
		call := phoneAccessWire(t, route)
		for _, kind := range phoneRequestTypes {
			t.Run(state+"/"+kind, func(t *testing.T) {
				msg := remote.Message{Type: kind, ID: state + kind, Pane: pane, Kind: "text", Data: "typed-by-phone"}
				if kind == "session_open" || kind == "session_close" {
					msg.Data = map[string]string{"engine": "claude", "key": "hidden"}
				}
				if strings.HasPrefix(kind, "term_") {
					msg.Pane = "existing"
					msg.Data = map[string]string{"session": "existing"}
				}
				if err := remoteRequestAccess(msg); err == nil {
					t.Fatal("off request passed", kind)
				}
				results := call(msg)
				raw, _ := json.Marshal(results)
				found := false
				for _, r := range results {
					if r.ID == msg.ID {
						found = true
						if r.Status != "refused" || r.Data != nil || !strings.Contains(r.Reason, "ptln remote access") || !strings.Contains(r.Reason, "off") {
							t.Fatal(r)
						}
					}
				}
				if !found {
					t.Fatal("missing refusal", results)
				}
				// Nothing about the refused session comes back: not its screen, title, engine or id.
				for _, private := range []string{"hidden", "claude"} {
					if strings.Contains(string(raw), private) {
						t.Fatal(private, string(raw))
					}
				}
			})
		}
		// The session list carries each included pane's own title and nothing of its neighbour.
		var rows []any
		for _, r := range call(remote.Message{Type: "sub", ID: "list", Pane: "sessions", Mode: "focus"}) {
			if r.Type == "sessions" {
				rows, _ = r.Data.([]any)
				if raw, _ := json.Marshal(r); strings.Contains(string(raw), "hidden") {
					t.Fatal(string(raw))
				}
			}
		}
		if len(rows) != len(included)/2 || len(rows) == 1 && (rows[0].(map[string]any)["pane"] != chosen || rows[0].(map[string]any)["title"] != "public title") {
			t.Fatal(state, rows)
		}
	}
	if out, _ := tmuxCmd("capture-pane", "-p", "-t", pane).Output(); strings.Contains(string(out), "typed-by-phone") {
		t.Fatal("input reached the session that is not included")
	}
	// Lists disclose no excluded metadata; configuration operations have no session content.
	for _, kind := range strings.Fields("push_info push_set delivery_set delivery_mute session_list term_list") {
		if err := remoteRequestAccess(remote.Message{Type: kind}); err != nil {
			t.Fatal(kind, err)
		}
	}
	if err := remoteRequestAccess(remote.Message{Type: "new_unknown_request"}); err == nil {
		t.Fatal("unknown request allowed")
	}
	// Malformed settings fail closed.
	if err := os.WriteFile(settingsPath(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := remoteRequestAccess(remote.Message{Type: "input", Pane: pane}); err == nil {
		t.Fatal("settings failure allowed access")
	}
}
