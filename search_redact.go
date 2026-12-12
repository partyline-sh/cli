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

// searchRedact replaces the credentials it recognises in text.
func searchRedact(text string) string {
	text = chatRecallPrivateKey.ReplaceAllString(text, "[private key redacted]")
	text = chatRecallSecretShape.ReplaceAllString(text, searchRedacted)
	text = searchAuth.ReplaceAllString(text, "${1}"+searchRedacted)
	text = searchBearer.ReplaceAllString(text, "${1}"+searchRedacted)
	text = searchURL.ReplaceAllString(text, "${1}"+searchRedacted+"@")
	text = searchUser.ReplaceAllString(text, "${1}"+searchRedacted)
	text = searchMysql.ReplaceAllString(text, "${1}"+searchRedacted)
	text = searchDashP.ReplaceAllString(text, "${1}"+searchRedacted)
	text = searchRedis.ReplaceAllString(text, "${1}"+searchRedacted)
	text = searchAssign.ReplaceAllString(text, "${1}${2}"+searchRedacted)
	text = searchCamel.ReplaceAllString(text, "${1}${2}"+searchRedacted)
	text = searchFlag.ReplaceAllString(text, "${1}"+searchRedacted)
	text = searchLabel.ReplaceAllString(text, "${1}"+searchRedacted)
	if !strings.Contains(text, "\n") {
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
