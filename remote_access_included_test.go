package main

import "testing"

// Valid operation fixtures assert statuses, payloads and effects. The off table
// separately exercises every refusal through the encrypted production channel.
func testPhoneAccessIncludedOperations(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"input and chat", TestRemoteInput},
		{"submit", TestRemoteTextSubmitsAfterPasteBurst},
		{"sessions", TestRemoteSessionManagerEncryptedDispatch},
		{"terminal close", TestRemoteTerminalClose},
		{"history", TestRemoteTerminalHistory},
		{"resize", TestRemoteResizeAndRestore},
		{"live input and screen", TestLiveTerminalInputAndCursor},
		{"live leases", TestLiveTerminalScopeAndOrder},
		{"transcripts", TestRemoteTranscriptRevisionsAndIsolation},
		{"uploads", TestUploadThroughThePhoneInputPath},
		{"chat cursor", TestChatCursorCommand},
		{"chat limit", TestRemoteChatLimit},
		{"jobs", TestRemoteJobsReadOnlyAndArtifactBoundary},
		{"loops", TestRemoteLoopControls},
	} {
		t.Run(tc.name, tc.run)
	}
}
