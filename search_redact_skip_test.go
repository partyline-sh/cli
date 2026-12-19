package main

import (
	"math/rand"
	"strings"
	"testing"
)

// searchRedactEveryPattern is searchRedact without the checks that skip a pattern: every pattern
// over every text, as it ran before them.
func searchRedactEveryPattern(text string) string {
	for _, st := range searchRedactSteps {
		text = st.re.ReplaceAllString(text, st.repl)
	}
	if !strings.Contains(text, "\n") {
		return text
	}
	lines := strings.Split(text, "\n")
	hide := false
	for i, line := range lines {
		switch {
		case hide && strings.TrimSpace(line) != "":
			lines[i], hide = searchRedacted, false
		case chatRecallLabelOnly.MatchString(line):
			hide = true
		}
	}
	return strings.Join(lines, "\n")
}

// Skipping a pattern whose words are not in the text never changes what is redacted: random text
// built from the patterns' own words, separators and the letters (?i) takes for ASCII ones gives
// the same result either way.
func TestSearchRedactSkipsChangeNothing(t *testing.T) {
	pieces := []string{
		"key", "KEY", "Key", "Key", "token", "Token", "TOKEN", "secret", "ſecret", "SECRET", "password", "Password",
		"passwd", "pwd", "Pwd", "passphrase", "credential", "api", "api_key", "api-key", "apiKey", "authorization",
		"Authorization", "bearer", "Bearer", "basic", "-u", "--user", "-p", "-a", "--", "-", "=", " = ", ":", ": ",
		" is ", " are ", "://", "@", "mysql", "mariadb", "sshpass", "docker", " login", "redis-cli", "sk-", "sk_",
		"ghp_", "github_pat_", "AQ.", "AIza", "AKIA", "eyJ", "-----BEGIN ", "RSA PRIVATE KEY-----", "-----END ",
		"abcdefgh12345678", "ABCDEFGHIJKLMNOP", "hunter2", "'q v'", `"q v"`, " ", "\n", "\t", "x", "monkey", ".",
		"user:pass", "https://", "Ab12Ab12Ab12Ab12Ab12Ab12", "_", "é",
	}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 20000; i++ {
		var b strings.Builder
		for n := 1 + r.Intn(12); n > 0; n-- {
			b.WriteString(pieces[r.Intn(len(pieces))])
		}
		in := b.String()
		if got, want := searchRedact(in), searchRedactEveryPattern(in); got != want {
			t.Fatalf("searchRedact(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

// Text with no credential words skips every pattern: what most of a history is.
func BenchmarkSearchRedactProse(b *testing.B) {
	text := strings.Repeat("the parser now caches the index and the tests build the widget layout again; ", 40)
	for i := 0; i < b.N; i++ {
		searchRedact(text)
	}
}
