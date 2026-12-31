package main

import (
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The local page's shared parts (docs/web-ui.md): every page loads ui.css and ui.js, nothing asks
// the browser's own dialogs, nothing relies on what the policy refuses, and the scripts' tests pass.
func TestLocalPagesShareOneShell(t *testing.T) {
	pages := 0
	err := fs.WalkDir(localPageFiles, "localpage", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := localPageFiles.ReadFile(path)
		text := string(b)
		switch {
		case strings.HasSuffix(path, ".html") && !strings.HasPrefix(path, "localpage/card/"):
			pages++
			for _, want := range []string{`href="/static/favicon.svg"`, `href="/static/ui.css"`, `src="/static/ui.js"`, `class="shell"`, `class="page-header"`, `<nav class="tabs"`, `class="page-footer"`, `content="dark"`} {
				if !strings.Contains(text, want) {
					t.Errorf("%s lacks %s", path, want)
				}
			}
			// The policy has no 'unsafe-inline': a style attribute or an inline script would not apply.
			if regexp.MustCompile(`(?i)\sstyle=|<style|<script>|\son[a-z]+=`).MatchString(text) {
				t.Errorf("%s has inline style or script, which the page's policy refuses", path)
			}
		case strings.HasSuffix(path, ".js") && !strings.HasPrefix(path, "localpage/card/"):
			for _, bad := range []string{"alert(", "window.confirm", "prompt(", "innerHTML", `setAttribute("style"`} {
				if strings.Contains(text, bad) {
					t.Errorf("%s uses %s", path, bad)
				}
			}
		}
		return nil
	})
	if err != nil || pages != 4 {
		t.Fatalf("read %d pages, err %v", pages, err)
	}
	if _, err := localPageFiles.ReadFile("localpage/page.css"); err == nil {
		t.Error("the old page.css is still embedded")
	}
}

func TestLocalPageScripts(t *testing.T) {
	files, _ := filepath.Glob("localpage/_*.test.js")
	if len(files) < 3 {
		t.Fatalf("found %d script tests: %v", len(files), files)
	}
	for _, f := range files {
		if _, err := localPageFiles.ReadFile(f); err == nil {
			t.Errorf("%s is embedded", f)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed here: the page's script tests did not run")
	}
	if out, err := exec.Command(node, append([]string{"--test"}, files...)...).CombinedOutput(); err != nil {
		t.Fatalf("node --test %s: %v\n%s", strings.Join(files, " "), err, out)
	}
}

// The card host page is one inline document (and the macOS viewer's window), so it copies the
// shared tokens instead of loading ui.css: each copy has ui.css's value.
func TestCardHostSharesTheTokens(t *testing.T) {
	vars := func(path string) map[string]string {
		b, err := localPageFiles.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, m := range regexp.MustCompile(`(--[a-z-]+):\s*([^;]+);`).FindAllStringSubmatch(string(b), -1) {
			if _, seen := out[m[1]]; !seen {
				out[m[1]] = strings.TrimSpace(m[2])
			}
		}
		return out
	}
	ui, host := vars("localpage/ui.css"), vars("localpage/card/host.css")
	same := map[string]string{"--bg": "--ground", "--fg": "--text", "--line": "--line", "--muted": "--muted", "--accent": "--accent",
		"--on-accent": "--on-accent", "--danger": "--red", "--panel": "--surface", "--button": "--button", "--button-line": "--button-line"}
	for h := range host {
		u, ok := same[h]
		if !ok {
			t.Errorf("host.css has %s, which matches no ui.css token", h)
			continue
		}
		if host[h] != ui[u] {
			t.Errorf("host.css %s = %s, ui.css %s = %s", h, host[h], u, ui[u])
		}
	}
	// The gallery scrolls its strip itself: scrollIntoView would scroll the page as well.
	if g, _ := localPageFiles.ReadFile("localpage/gallery.js"); strings.Contains(string(g), "scrollIntoView") {
		t.Error("gallery.js uses scrollIntoView")
	}
}
