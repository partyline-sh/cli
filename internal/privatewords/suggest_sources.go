package privatewords

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var ghAccount = regexp.MustCompile(`(?:account|as) ([A-Za-z0-9][A-Za-z0-9-]*)`)

// github lists the accounts `gh` is logged in to and the organisations each belongs to. Logins
// only. The token goes to gh through its environment and is never kept or printed.
func (c *collector) github() {
	status := c.run(nil, "gh", "auth", "status")
	seen := map[string]bool{}
	for _, m := range ghAccount.FindAllStringSubmatch(status, -1) {
		acct := m[1]
		if seen[acct] {
			continue
		}
		seen[acct] = true
		c.add(acct, "GitHub", "gh auth status: an account you are logged in to")
		tok := c.run(nil, "gh", "auth", "token", "--user", acct)
		if tok == "" || strings.ContainsAny(tok, " \n") {
			continue
		}
		orgs, err := c.m.Run([]string{"GH_TOKEN=" + tok}, "gh", "api", "user/orgs", "--jq", ".[].login")
		if err != nil {
			continue
		}
		for _, o := range strings.Fields(orgs) {
			c.add(o, "GitHub", "an organisation of the GitHub account "+acct)
		}
	}
}

// projectFolders lists the names of the folders directly inside each code directory. It reads the
// directory listing only: nothing inside a project is opened.
func (c *collector) projectFolders() {
	for _, dir := range c.m.codeDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			n := e.Name()
			if !e.IsDir() || strings.HasPrefix(n, ".") || c.generic(n) {
				continue
			}
			c.add(n, "project folders", "a folder in "+dir)
		}
	}
}

// codeDirs: the configured folders; else the parents of repositories sessions ran in (under home,
// never home itself, never inside a dot-folder); else the usual places.
func (m Machine) codeDirs() []string {
	if len(m.CodeDirs) > 0 {
		return m.CodeDirs
	}
	set := map[string]bool{}
	for _, d := range m.SeenDirs {
		if p := repoParent(m.Home, d); p != "" {
			set[p] = true
		}
	}
	var out []string
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	if len(out) > 0 {
		return out
	}
	for _, n := range []string{"dev", "code", "src", "projects"} {
		if st, err := os.Stat(filepath.Join(m.Home, n)); err == nil && st.IsDir() {
			out = append(out, filepath.Join(m.Home, n))
		}
	}
	return out
}

func repoParent(home, dir string) string {
	if home == "" {
		return ""
	}
	rel, err := filepath.Rel(home, dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if strings.HasPrefix(part, ".") {
			return ""
		}
	}
	for d := dir; d != home && d != filepath.Dir(d); d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			if p := filepath.Dir(d); p != home {
				return p
			}
			return ""
		}
	}
	return ""
}

// publicNames: the repository's own folder name, and the owner and name of its origin remote.
// A repository about to be published names itself; suggesting that would block every commit.
func (m Machine) publicNames() map[string]bool {
	out := map[string]bool{}
	if m.RepoDir == "" {
		return out
	}
	out[strings.ToLower(filepath.Base(m.RepoDir))] = true
	if m.Run == nil {
		return out
	}
	url, err := m.Run(nil, "git", "-C", m.RepoDir, "remote", "get-url", "origin")
	if err != nil {
		return out
	}
	url = strings.TrimSuffix(strings.TrimSpace(url), ".git")
	parts := strings.FieldsFunc(url, func(r rune) bool { return r == '/' || r == ':' })
	if n := len(parts); n >= 2 {
		out[strings.ToLower(parts[n-1])] = true
		out[strings.ToLower(parts[n-2])] = true
	}
	return out
}

var stopWords = set(`dev src source sources test tests tmp temp docs doc web www app apps api mobile
lib libs bin build dist out scripts script tools tool archive archives backup backups old misc
scratch sandbox playground experiments experiment notes downloads download projects project code
work personal clients client forks fork vendor examples example demo demos sample samples data
assets config configs dotfiles infra server servers frontend backend site sites website
node_modules go python rust java node js ts golang swift root admin user users home local
localhost default github gitlab bitbucket origin main master desktop documents library public
shared share private repos repo git ssh mac macbook imac linux ubuntu debian windows`)

// shortWords backs up the system dictionary for common words of four letters or fewer.
var shortWords = set(`the and for new old box lab hub kit pad ops one two red blue green core base
main live beta next text blog shop mail chat game news test play wiki note book home site page
data file sync push pull back draw plan task team time work`)

var genericLocal = set(`me hi hello info contact admin mail dev git root user noreply no-reply`)

var publicMail = set(`gmail.com googlemail.com outlook.com hotmail.com live.com icloud.com me.com
mac.com yahoo.com proton.me protonmail.com pm.me fastmail.com hey.com aol.com gmx.com`)

var publicHosts = set(`github.com ssh.github.com gitlab.com bitbucket.org localhost 127.0.0.1 ::1`)

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// LoadDict reads the short words of a system word list (/usr/share/dict/words), lower-cased.
func LoadDict(path string) map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, w := range strings.Fields(string(b)) {
		if len(w) <= 4 {
			out[strings.ToLower(w)] = true
		}
	}
	return out
}
