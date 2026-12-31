package engine

import (
	"reflect"
	"testing"
)

// No test asks the installed opencode for its version. The tests written for the flag as
// opencode 1 takes it run as opencode 1; the ones below set the version they are about.
func init() { OpencodeMajor = func() int { return 1 } }

func opencodeIs(t *testing.T, major int) {
	t.Helper()
	prev := OpencodeMajor
	OpencodeMajor = func() int { return major }
	t.Cleanup(func() { OpencodeMajor = prev })
}

func TestOpencodeVersionIsReadFromItsOwnOutput(t *testing.T) {
	for out, want := range map[string]int{"opencode v2.4.4\n": 2, "2.4.4\n": 2, "1.18.4": 1, "v1.0.0-beta\n": 1, "": 0, "command not found": 0, "version two": 0} {
		if got := parseOpencodeMajor(out); got != want {
			t.Errorf("parseOpencodeMajor(%q) = %d, want %d", out, got, want)
		}
	}
}

// On opencode 2, and when the version cannot be read, an interactive session is refused a model
// flag, with what to do instead; `opencode run` takes one in every version; opencode 1 is as it was.
func TestOpencodeInteractiveTakesAModelFlagOnlyOnVersionOne(t *testing.T) {
	const project = `opencode 2 takes the model of an interactive session from the "model" key of the project's opencode.json, which partyline does not write`
	for major, want := range map[int]string{
		2: "--model acme/secure-large cannot be set for opencode 2: its interactive command takes no model flag. " + project,
		0: "--model acme/secure-large cannot be set for opencode: its version could not be read (`opencode --version`), so it is treated as opencode 2, and " + project,
	} {
		opencodeIs(t, major)
		for _, argv := range [][]string{nil, {"opencode"}, {"opencode", "--session", "id1"}, {"opencode", "--continue"}} {
			if got, err := WithSessionModel("opencode", argv, "acme/secure-large"); err == nil || err.Error() != want {
				t.Errorf("opencode %d, %v: %v, %v\nwant %s", major, argv, got, err, want)
			}
		}
		got, err := WithSessionModel("opencode", []string{"opencode", "run", "say hi"}, "acme/secure-large")
		if want := []string{"opencode", "run", "say hi", "-m", "acme/secure-large"}; err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("opencode %d, run: %v, %v", major, got, err)
		}
	}
	opencodeIs(t, 1)
	got, err := WithSessionModel("opencode", []string{"opencode", "--session", "id1"}, "acme/secure-large")
	if want := []string{"opencode", "-m", "acme/secure-large", "--session", "id1"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("opencode 1: %v, %v", got, err)
	}
}
