package privatewords

import (
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Candidate is one word suggest proposes, with where it came from.
type Candidate struct {
	Word   string
	Source string // the group it is printed under, and the `# auto:` comment it is written with
	Why    string // what exactly produced it, for --explain
}

// Machine is everything suggest reads about the person running it. Every field is a value or a
// function so a test can describe a whole fake machine.
type Machine struct {
	Home string
	User string // $USER
	GOOS string
	// Run runs a command and returns its standard output (and error output, for `gh auth status`).
	// env is added to the environment. It must not print anything.
	Run   func(env []string, name string, args ...string) (string, error)
	Addrs func() ([]net.Addr, error)
	// RepoDir is the top of the repository suggest runs in ("" outside one); its own name and the
	// owner and name of its origin remote are public by definition and never suggested.
	RepoDir string
	// CodeDirs are the folders whose sub-folder NAMES are project and client names. Empty: derived
	// from SeenDirs, else the usual places under Home.
	CodeDirs []string
	SeenDirs []string // directories sessions have run in
	Offline  bool     // skip sources that use the network (GitHub)
	Dict     map[string]bool
}

// Suggest gathers candidates from every source, deduplicated (the first source wins) and with
// generic words removed. It reads names only: never the contents of a project folder.
func Suggest(m Machine) []Candidate {
	c := &collector{m: m, seen: map[string]bool{}, skip: m.publicNames()}
	c.gitIdentity()
	c.homeAndHost()
	c.lan()
	c.sshHosts()
	if !m.Offline {
		c.github()
	}
	c.projectFolders()
	return c.out
}

type collector struct {
	m    Machine
	out  []Candidate
	seen map[string]bool
	skip map[string]bool
}

func (c *collector) add(word, source, why string) {
	w := strings.TrimSpace(word)
	k := strings.ToLower(w)
	if len([]rune(w)) < 3 || c.seen[k] || c.skip[k] || stopWords[k] || onlyDigits.MatchString(w) {
		return
	}
	c.seen[k] = true
	c.out = append(c.out, Candidate{Word: w, Source: source, Why: why})
}

// defaultHost is a name a computer is sold with ("MacBook-Air.local", "iMac (2)"): the same on
// millions of machines, so it identifies nobody and would block ordinary text.
var defaultHost = regexp.MustCompile(`(?i)^(macbook|macbook[- ]?(air|pro)|imac|mac[- ]?(mini|studio|pro)|localhost|raspberrypi|ubuntu|debian)([- ]?\(?[0-9]+\)?)?(\.(local|lan|home))?$`)

var onlyDigits = regexp.MustCompile(`^[0-9]+$`)

func (c *collector) run(env []string, name string, args ...string) string {
	if c.m.Run == nil {
		return ""
	}
	out, err := c.m.Run(env, name, args...)
	if err != nil && name != "gh" {
		return ""
	}
	return strings.TrimSpace(out)
}

func (c *collector) gitIdentity() {
	type q struct {
		args  []string
		where string
	}
	qs := []q{{[]string{"config", "--global", "--get"}, "git config --global"}}
	if c.m.RepoDir != "" {
		qs = append(qs, q{[]string{"-C", c.m.RepoDir, "config", "--get"}, "this repository's git config"})
	}
	for _, x := range qs {
		if name := c.run(nil, "git", append(x.args, "user.name")...); name != "" {
			why := x.where + " user.name"
			if f := strings.Fields(name); len(f) > 1 {
				c.add(name, "git identity", why)
			}
			for _, w := range strings.Fields(name) {
				c.add(w, "git identity", "a word of "+why)
			}
		}
		if email := c.run(nil, "git", append(x.args, "user.email")...); email != "" {
			c.email(email, x.where+" user.email")
		}
	}
}

func (c *collector) email(email, why string) {
	local, domain, ok := strings.Cut(strings.ToLower(email), "@")
	if !ok {
		return
	}
	c.add(email, "git identity", why)
	if !genericLocal[local] {
		c.add(local, "git identity", "the part before @ of "+why)
	}
	if publicMail[domain] || strings.HasSuffix(domain, "noreply.github.com") {
		return
	}
	c.add(domain, "git identity", "the domain of "+why)
	if label, _, ok := strings.Cut(domain, "."); ok {
		c.add(label, "git identity", "the domain name of "+why)
	}
}

func (c *collector) homeAndHost() {
	if c.m.Home != "" {
		c.add(c.m.Home, "home and user", "your home directory")
		c.add(filepath.Base(c.m.Home), "home and user", "the last part of your home directory")
	}
	c.add(c.m.User, "home and user", "$USER")
	if h := c.run(nil, "hostname"); h != "" && !defaultHost.MatchString(h) {
		c.add(h, "host names", "hostname")
		if short, _, ok := strings.Cut(h, "."); ok {
			c.add(short, "host names", "hostname, without its domain")
		}
	}
	if c.m.GOOS == "darwin" {
		for _, k := range []string{"ComputerName", "LocalHostName"} {
			if v := c.run(nil, "scutil", "--get", k); !defaultHost.MatchString(v) {
				c.add(v, "host names", "scutil --get "+k)
			}
		}
	}
}

func (c *collector) lan() {
	if c.m.Addrs == nil {
		return
	}
	addrs, _ := c.m.Addrs()
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.To4() == nil || !lanAddress(ipn.IP.To4()) {
			continue
		}
		c.add(ipn.IP.String(), "LAN addresses", "an address of this machine")
	}
}

// lanAddress: private and carrier-grade (Tailscale) ranges, except Docker's default bridge, which
// is the same on every machine.
func lanAddress(ip net.IP) bool {
	if ip[0] == 172 && ip[1] == 17 {
		return false
	}
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10")
	return ip.IsPrivate() || cgnat.Contains(ip)
}

func (c *collector) sshHosts() {
	b, err := os.ReadFile(filepath.Join(c.m.Home, ".ssh", "config"))
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(b), "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(strings.ReplaceAll(line, "=", " "))
		if len(f) < 2 {
			continue
		}
		key := strings.ToLower(f[0])
		if key != "host" && key != "hostname" {
			continue
		}
		for _, v := range f[1:] {
			if strings.ContainsAny(v, "*?!%") || publicHosts[strings.ToLower(v)] {
				continue
			}
			if key == "host" && c.generic(v) {
				continue
			}
			c.add(v, "ssh hosts", "~/.ssh/config "+f[0])
		}
	}
}

// generic is a stop word or a common English word of four letters or fewer.
func (c *collector) generic(w string) bool {
	k := strings.ToLower(w)
	return stopWords[k] || (len(k) <= 4 && (c.m.Dict[k] || shortWords[k]))
}
