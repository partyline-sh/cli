package surfacegen

import (
	"os"
	"partyline.sh/partyline/internal/artifactlock"
	"path/filepath"
	"strings"
	"testing"
)

const repoRoot = "../.."

// testRoots is this checkout, with web/ when it is present (the monorepo) and without it otherwise.
var testRoots = DefaultRoots(repoRoot, "")

// needWeb skips a test about the website's artifacts when web/ is not checked out.
func needWeb(t *testing.T) {
	t.Helper()
	if testRoots.Web == "" {
		t.Skip("web/ not present: llms.txt and the docs pages live in partyline-sh/web")
	}
}

// A generated artifact feeds a diff-based drift gate. If generation were not deterministic the
// gate would fire on every run and be turned off within a week.
func TestGenerationIsDeterministic(t *testing.T) {
	a, err := Files(testRoots)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Files(testRoots)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != len(b) {
		t.Fatalf("file count differs between runs: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Path != b[i].Path {
			t.Fatalf("file order differs: %s vs %s", a[i].Path, b[i].Path)
		}
		if string(a[i].Body) != string(b[i].Body) {
			t.Errorf("%s differs between two runs of the generator", a[i].Path)
		}
	}
}

// Every artifact must announce that it is generated. A reader who has never heard of this package
// still needs to know not to edit the file, and to know the one command that regenerates it.
func TestEveryArtifactCarriesTheBanner(t *testing.T) {
	files, err := Files(testRoots)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		body := string(f.Body)
		// llms.txt is consumed by language models as prose; a do-not-edit banner would be noise
		// in the one place the audience is a model. It is covered by the drift check instead.
		if strings.HasPrefix(f.Path, "web/public/llms") {
			continue
		}
		// The migrations archive is a gzip stream: there is nowhere to put a text banner, and the
		// point of shipping it as an archive is that the SQL inside is byte-identical to what ran
		// against production. Annotating those files would defeat that. Covered by the determinism
		// check above and by the drift check, exactly like llms.txt.
		if strings.HasSuffix(f.Path, ".tar.gz") {
			continue
		}
		// The website's installer is a byte copy of scripts/install.sh, the file the installer
		// tests run: a banner would make the published script differ from the tested one.
		if strings.HasSuffix(f.Path, "public/install.sh") {
			continue
		}
		if !strings.Contains(body, "GENERATED — DO NOT EDIT") {
			t.Errorf("%s has no do-not-edit banner", f.Path)
		}
		if !strings.Contains(body, "make surface-gen") {
			t.Errorf("%s does not say how to regenerate it", f.Path)
		}
	}
}

// The drift gate itself. If Check cannot notice a hand edit, `make surface-check` is decoration.
func TestCheckDetectsAHandEdit(t *testing.T) {
	// Registered BEFORE the restore below so it runs AFTER it: cleanups are LIFO, and a
	// deferred release would free the lock while the artifact was still hand-edited —
	// which left a window the reader still fell into (1 in 25 under stress).
	t.Cleanup(artifactlock.Acquire())
	files, err := Files(testRoots)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no artifacts declared")
	}
	// A partially generated file (the man page) accepts hand edits outside its region by design.
	for len(files) > 0 && files[0].Partial {
		files = files[1:]
	}
	target := filepath.Join(repoRoot, filepath.FromSlash(files[0].Path))
	original, err := os.ReadFile(target)
	if err != nil {
		t.Skipf("%s not generated yet — run `make surface-gen`", files[0].Path)
	}
	t.Cleanup(func() { _ = os.WriteFile(target, original, 0o644) })

	if stale, _ := Check(testRoots); len(stale) != 0 {
		t.Fatalf("tree is already stale before the mutation: %v — run `make surface-gen`", stale)
	}
	if err := os.WriteFile(target, append(original, []byte("\n// a human edited this\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	stale, err := Check(testRoots)
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 1 || stale[0] != files[0].Path {
		t.Errorf("Check() = %v, want exactly [%s] — a hand edit went unnoticed", stale, files[0].Path)
	}
}

// The llms files exist to tell a model what partyline IS. The versions on disk before this package
// described a three-feature product and had not been touched since 5 July. Assert the generated
// ones actually mention the capabilities that make up most of the product now, so a future edit to
// the prose constants cannot quietly regress them.
func TestLLMsFilesDescribeTheCurrentProduct(t *testing.T) {
	needWeb(t)
	files, err := Files(testRoots)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !strings.HasPrefix(f.Path, "web/public/llms") {
			continue
		}
		body := strings.ToLower(string(f.Body))
		// The terms a model must find to describe the product correctly. Each previous list was
		// replaced when the thing it named was removed — "work board" with the board, then crank,
		// the verify gate, the daemon and the fleet with the control plane. Asserting a term for
		// something that no longer exists demands the artifact advertise a phantom, which is this
		// test's own failure mode pointed backwards.
		for _, want := range []string{"worktree", "session", "memory/", "agents.md", "/docs/cli"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s never mentions %q", f.Path, want)
			}
		}
		// The support matrix is the specific place overclaiming is tempting and harmful. It used
		// to be the Context Threads wiring ("claude code only"); it is now the per-turn hook,
		// where the honest claims are that Gemini is wired from its documented event mapping but
		// UNTESTED, and that codex disables an untrusted hook SILENTLY. Saying the hook simply
		// works everywhere would be the same false capability claim in a new place.
		for _, want := range []string{"untested", "silently"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not state the per-engine hook limitation (missing %q)", f.Path, want)
			}
		}
	}
}

// The man page's command reference is generated, escaped so no line can be read as a macro.
func TestManCommandReferenceEscapes(t *testing.T) {
	out := string(genManCommands())
	for i, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, ".") {
			macro := strings.Fields(line)[0]
			switch macro {
			case ".SH", ".SS", ".PP", ".nf", ".fi", ".TP", ".B":
			default:
				t.Fatalf("line %d starts an unexpected macro %q: %s", i+1, macro, line)
			}
		}
	}
	if !strings.Contains(out, `.SS ptln loop`) || !strings.Contains(out, `\-\-worktree`) {
		t.Fatalf("missing expected commands or flags:\n%.400s", out)
	}
	if roffLine(".partyline/jobs.yaml") != `\&.partyline/jobs.yaml` {
		t.Fatal("a leading dot was not escaped")
	}
}
