package main

import "testing"

func TestTranscriptCapabilityIsToldPerSession(t *testing.T) {
	for engine, want := range map[string]string{"claude": "true", "codex": "true", "opencode": "true", "gemini": "false", "goose": "false", "shell": "", "": ""} {
		row := map[string]string{"engine": engine}
		transcriptCapability(row)
		if row["transcriptReader"] != want {
			t.Errorf("%q: transcriptReader %q, want %q", engine, row["transcriptReader"], want)
		}
	}
}
