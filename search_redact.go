package main

import (
	"regexp"
	"strings"
)

// Redaction for the search index. Best effort: it recognises the shapes below and nothing
// else, so a credential written any other way is indexed as it stands.
//
// A value is replaced and the words around it are kept, so the line it is on can still be found:
//
//   - a private key block, and the token shapes `ptln chat history` knows (sk-…, ghp_…,
//     github_pat_…, AIza…, AKIA…, a JWT);
//   - NAME=value and --name value where the name's last word is KEY, TOKEN, SECRET, PASSWORD,
//     PASSWD or PWD (API_KEY=…, --api-key …, accessToken=…);
//   - the password of -u user:pass, of scheme://user:pass@host, of mysql's -p<pass>, and of
//     sshpass -p, docker login -p and redis-cli -a;
//   - what follows Authorization: or Bearer;
//   - in prose, the word after "password:", "token is", "secret =" and the like, and the line
//     after a line that is only such a label.

const searchRedacted = "[redacted]"

var (
	searchSecretWord = `(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD|PWD)`
	searchValue      = `(?:"[^"\n]*"|'[^'\n]*'|[^\s"']\S*)`
	// NAME=value: the name is words joined by _ or -, the last one a secret word, or camelCase
	// ending in one. A longer word that merely ends in "key" (monkey=) is not a name.
	searchAssign = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_-])((?:[A-Za-z0-9]+[_-])*` + searchSecretWord + `\s*=\s*)` + searchValue)
	searchCamel  = regexp.MustCompile(`(^|[^A-Za-z0-9_-])([A-Za-z0-9]*[a-z0-9](?:Key|Token|Secret|Password|Passwd|Pwd)\s*=\s*)` + searchValue)
	searchFlag   = regexp.MustCompile(`(?i)(\s--?(?:[a-z0-9]+-)*(?:key|token|secret|password|passwd|pwd)\s+)` + searchValue)
	searchUser   = regexp.MustCompile(`((?:^|\s)(?:-u|--user)(?:\s+|=)["']?[^\s:"']+:)[^\s"']+`)
	searchURL    = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^\s/:@]*:)[^\s/@]+@`)
	searchMysql  = regexp.MustCompile(`(\b(?:mysql|mysqldump|mysqladmin|mariadb)\b[^\n|;&]*?\s-p)[^\s-]\S*`)
	searchDashP  = regexp.MustCompile(`(\b(?:sshpass|docker\s+login)\b[^\n|;&]*?\s-p\s+)` + searchValue)
	searchRedis  = regexp.MustCompile(`(\bredis-cli\b[^\n|;&]*?\s-a\s+)` + searchValue)
	searchAuth   = regexp.MustCompile(`(?i)(\bauthorization\s*[:=]\s*["']?(?:(?:bearer|basic|token)\s+)?)[^\s"']+`)
	searchBearer = regexp.MustCompile(`(?i)(\bbearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	searchLabel  = regexp.MustCompile(`(?i)(\b(?:password|passphrase|passwd|secret|token|api[ _-]?key|credential)s?\b\s*(?::|=|\bis\b|\bare\b)\s*)` + searchValue)
)

// searchRedact replaces the credentials it recognises in text. Each pattern runs only when the
// text holds the words it cannot match without (searchRedactSteps): most text holds none, and
// running the patterns over it anyway was most of what indexing cost.
func searchRedact(text string) string {
	low := searchLower(text)
	for _, st := range searchRedactSteps {
		if !st.may(text, low) {
			continue
		}
		if next := st.re.ReplaceAllString(text, st.repl); next != text {
			text, low = next, searchLower(next)
		}
	}
	if !strings.Contains(text, "\n") || !containsAny(low, searchLabelWords...) {
		return text
	}
	// A line that is only a label: the value is on the next line that has anything on it.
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

// searchRedactStep is one pattern, its replacement, and what the text must hold for it to match.
// may is given the text and searchLower of it.
type searchRedactStep struct {
	re   *regexp.Regexp
	repl string
	may  func(text, low string) bool
}

var (
	searchSecretWords = []string{"key", "token", "secret", "password", "passwd", "pwd"}
	searchLabelWords  = []string{"password", "passphrase", "passwd", "secret", "token", "key", "authorization", "credential"}
	searchShapeStarts = []string{"sk_", "sk-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "AQ.", "AIza", "AKIA", "eyJ"}
)

// The order is the order they run in, as before the checks were added.
var searchRedactSteps = []searchRedactStep{
	{chatRecallPrivateKey, "[private key redacted]", func(t, _ string) bool { return strings.Contains(t, "-----BEGIN ") }},
	{chatRecallSecretShape, searchRedacted, func(t, _ string) bool { return containsAny(t, searchShapeStarts...) }},
	{searchAuth, "${1}" + searchRedacted, func(_, l string) bool { return strings.Contains(l, "authorization") }},
	{searchBearer, "${1}" + searchRedacted, func(_, l string) bool { return strings.Contains(l, "bearer") }},
	{searchURL, "${1}" + searchRedacted + "@", func(t, _ string) bool { return strings.Contains(t, "://") }},
	{searchUser, "${1}" + searchRedacted, func(t, _ string) bool { return strings.Contains(t, "-u") }},
	{searchMysql, "${1}" + searchRedacted, func(t, _ string) bool { return containsAny(t, "mysql", "mariadb") }},
	{searchDashP, "${1}" + searchRedacted, func(t, _ string) bool { return containsAny(t, "sshpass", "docker") }},
	{searchRedis, "${1}" + searchRedacted, func(t, _ string) bool { return strings.Contains(t, "redis-cli") }},
	{searchAssign, "${1}${2}" + searchRedacted, func(t, l string) bool { return strings.Contains(t, "=") && containsAny(l, searchSecretWords...) }},
	{searchCamel, "${1}${2}" + searchRedacted, func(t, l string) bool { return strings.Contains(t, "=") && containsAny(l, searchSecretWords...) }},
	{searchFlag, "${1}" + searchRedacted, func(t, l string) bool { return strings.Contains(t, "-") && containsAny(l, searchSecretWords...) }},
	{searchLabel, "${1}" + searchRedacted, func(_, l string) bool { return containsAny(l, searchLabelWords...) }},
}

// searchLower lower-cases text the way a (?i) pattern compares it with an ASCII word: the Kelvin
// sign lower-cases to k already, and the long s, which (?i) takes for s, is made one.
func searchLower(text string) string {
	return strings.ReplaceAll(strings.ToLower(text), "ſ", "s")
}

func containsAny(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}
