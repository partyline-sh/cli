package privatewords

import (
	"os"
	"path/filepath"
	"strings"
)

// ListHeader starts a new list file.
const ListHeader = `# Private words: never to be committed. Kept outside every working tree.
# One per line. A plain line is a word or phrase, matched case-insensitively as a whole word.
# A line starting re: is a Go regular expression. Text after " #" is a comment (the source).
# ptln private-words --help explains the rest.
`

// IgnoreHeader starts a new ignore file.
const IgnoreHeader = `# Suggestions you rejected: ptln private-words suggest never offers these again.
`

// Append adds lines to a list or ignore file, creating it (mode 0600, parent 0700) with header
// when it does not exist. The file stays 0600 whatever umask the caller has.
func Append(path, header string, lines []string) error {
	if len(lines) == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var b strings.Builder
	if len(old) == 0 {
		b.WriteString(header)
	} else {
		b.Write(old)
		if old[len(old)-1] != '\n' {
			b.WriteByte('\n')
		}
	}
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
	return writePrivate(path, b.String())
}

// Remove deletes the lines whose pattern matches one of keys (lower-cased), keeping comments and
// every other line as written. It reports how many lines it removed.
func Remove(path string, keys map[string]bool) (int, error) {
	old, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var kept []string
	n := 0
	for _, raw := range strings.SplitAfter(string(old), "\n") {
		line := strings.TrimSpace(raw)
		if j := strings.Index(line, " #"); j >= 0 {
			line = strings.TrimSpace(line[:j])
		}
		if line != "" && !strings.HasPrefix(line, "#") && keys[strings.ToLower(line)] {
			n++
			continue
		}
		kept = append(kept, raw)
	}
	if n == 0 {
		return 0, nil
	}
	return n, writePrivate(path, strings.Join(kept, ""))
}

func writePrivate(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
