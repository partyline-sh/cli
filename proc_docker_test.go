package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The docker wrapper and the container lists. A fake docker stands in for the real one on a test
// PATH; no test runs the real docker.

// fakeDockerPath puts the wrapper's folder first and a fake docker after it, which writes each
// argument it gets on a line of its own. It returns the log.
func fakeDockerPath(t *testing.T) (log string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := procBinDir()
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	fake := t.TempDir()
	log = filepath.Join(t.TempDir(), "args")
	for _, tool := range []string{"docker", "docker-compose"} {
		// The wrapper's own folder holds something named docker too: it must be passed over.
		_ = os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\necho wrapper ran itself >&2\nexit 99\n"), 0o700)
		script := "#!/bin/sh\necho " + tool + " >> " + log + "\nfor a in \"$@\"; do echo \"$a\" >> " + log + "; done\n"
		if err := os.WriteFile(filepath.Join(fake, tool), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+fake+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Setenv("PARTYLINE", "1")
	t.Setenv("PARTYLINE_SESSION_KEY", "sess-docs")
	was := dockerExec
	t.Cleanup(func() { dockerExec = was })
	dockerExec = func(path string, args []string) error { return exec.Command(path, args...).Run() }
	return log
}

func wrapRun(t *testing.T, log string, argv ...string) []string {
	t.Helper()
	_ = os.Remove(log)
	if code := dockerWrapMain(argv); code != 0 {
		t.Fatalf("%v: exit %d", argv, code)
	}
	b, _ := os.ReadFile(log)
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func TestDockerWrapLabelsRunAndCreate(t *testing.T) {
	log := fakeDockerPath(t)
	for argv, want := range map[string]string{
		"docker run --rm -p 5432:5432 -e A=b postgres:16": "docker run --label sh.partyline.session=sess-docs --rm -p 5432:5432 -e A=b postgres:16",
		"docker --context colima create redis":            "docker --context colima create --label sh.partyline.session=sess-docs redis",
		"docker container run -d --name db postgres":      "docker container run --label sh.partyline.session=sess-docs -d --name db postgres",
		"docker ps -a":                                     "docker ps -a",
		"docker logs -f db":                                "docker logs -f db",
		"docker compose -f x/compose.yml up -d":            "docker compose -f x/compose.yml up -d",
		"docker-compose -p shop --project-directory /w up": "docker-compose -p shop --project-directory /w up",
	} {
		if got := strings.Join(wrapRun(t, log, strings.Fields(argv)...), " "); got != want {
			t.Errorf("%s\n got %s\nwant %s", argv, got, want)
		}
	}
}

func TestDockerWrapRecordsComposeStarts(t *testing.T) {
	log := fakeDockerPath(t)
	cwd, _ := os.Getwd()
	wrapRun(t, log, "docker", "compose", "-f", "x/compose.yml", "up", "-d")
	wrapRun(t, log, "docker", "compose", "logs")
	wrapRun(t, log, "docker-compose", "-p", "shop", "--project-directory", "/w", "run", "web")
	lines := readComposeLines()
	if len(lines) != 2 {
		t.Fatalf("lines: %+v", lines)
	}
	if lines[0].Session != "sess-docs" || lines[0].Folder != filepath.Join(cwd, "x") || lines[0].Project != "" {
		t.Errorf("first: %+v", lines[0])
	}
	if lines[1].Folder != "/w" || lines[1].Project != "shop" {
		t.Errorf("second: %+v", lines[1])
	}
}

func TestDockerWrapWithoutRealDockerSaysSo(t *testing.T) {
	fakeDockerPath(t)
	t.Setenv("PATH", procBinDir())
	if code := dockerWrapMain([]string{"docker", "ps"}); code != 127 {
		t.Fatalf("exit %d, want 127 as a missing docker gives", code)
	}
}

// The script itself, when the ptln it names is gone: the next docker, untouched.
func TestDockerWrapScriptFallsBackToTheRealDocker(t *testing.T) {
	log := fakeDockerPath(t)
	path := filepath.Join(procBinDir(), "docker")
	if err := os.WriteFile(path, []byte(dockerWrapperScript("docker", "/nonexistent/ptln")), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(path, "run", "--rm", "x y").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if b, _ := os.ReadFile(log); string(b) != "docker\nrun\n--rm\nx y\n" {
		t.Fatalf("args: %q", b)
	}
}

func TestDockerWrapperFirstOnEverySessionPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", "/usr/bin:"+procBinDir()+":/bin")
	env := tmuxIdentityEnv(Spec{Key: "k"})
	want := "PATH=" + procBinDir() + ":/usr/bin:/bin"
	found := false
	for _, e := range env {
		found = found || e == want
	}
	if !found {
		t.Fatalf("identity env %v lacks %s", env, want)
	}
}

func dockerJSON(id, name, image, ports, created string, labels map[string]string) string {
	var l []string
	for k, v := range labels {
		l = append(l, k+"="+v)
	}
	b, _ := json.Marshal(map[string]string{"ID": id, "Names": name, "Image": image, "Ports": ports, "CreatedAt": created, "Labels": strings.Join(l, ","), "State": "running"})
	return string(b) + "\n"
}

func dockerAt(d time.Duration) string { return procBase.Add(d).Format("2006-01-02 15:04:05 -0700 MST") }

// containerFixture: docs open in /work/docs, a fake docker on PATH, compose lines written.
func containerFixture(t *testing.T, ps string, lines ...composeLine) *fakeMachine {
	t.Helper()
	f := &fakeMachine{extra: map[string]string{"docker ps": ps}}
	f.add(100, 50, 0, "claude")
	f.install(t)
	fakeDockerPath(t)
	for _, l := range lines {
		if err := appendComposeLine(l); err != nil {
			t.Fatal(err)
		}
	}
	fakePanes(t, docsPane())
	return f
}

func findContainer(st procState, id string) (session string, e procEntry, ok bool) {
	for _, s := range st.Sessions {
		for _, e := range s.Entries {
			if e.Container == id {
				return s.ID, e, true
			}
		}
	}
	for _, e := range st.Before {
		if e.Container == id {
			return "", e, true
		}
	}
	return "", procEntry{}, false
}

func TestDockerContainersGroupBySession(t *testing.T) {
	compose := func(project string) map[string]string {
		return map[string]string{"com.docker.compose.project.working_dir": "/work/docs", "com.docker.compose.project": project}
	}
	ps := dockerJSON("aaa111", "db", "postgres:16", "0.0.0.0:5432->5432/tcp, :::5432->5432/tcp", dockerAt(time.Minute), map[string]string{dockerSessionLabel: "sess-docs"}) +
		dockerJSON("bbb222", "docs-web-1", "nginx", "0.0.0.0:8080->80/tcp", dockerAt(12*time.Minute), compose("docs")) +
		dockerJSON("ccc333", "docs-old-1", "redis", "", dockerAt(2*time.Minute), compose("docs")) +
		dockerJSON("ddd444", "other-api-1", "api", "", dockerAt(12*time.Minute+30*time.Second), compose("other")) +
		dockerJSON("eee555", "loose", "alpine", "", dockerAt(time.Minute), nil) +
		dockerJSON("fff666", "docs-late-1", "redis", "", dockerAt(40*time.Minute), compose("docs"))
	containerFixture(t, ps,
		composeLine{Session: "sess-docs", Folder: "/work/docs", At: procBase.Add(-20 * time.Minute)},
		composeLine{Session: "sess-docs", Folder: "/work/docs", Project: "docs", At: procBase.Add(10 * time.Minute)})
	st, err := procScanNow(procBase.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if s, e, _ := findContainer(st, "aaa111"); s != "sess-docs" || e.Match != procStartedHere || fmt.Sprint(e.Ports) != "[5432]" || e.Image != "postgres:16" {
		t.Errorf("labelled: %s %+v", s, e)
	}
	if s, e, _ := findContainer(st, "bbb222"); s != "sess-docs" || e.Match != procByCompose {
		t.Errorf("compose within 5 minutes of its line: %s %+v", s, e)
	}
	if s, e, _ := findContainer(st, "ccc333"); s != "" || e.Match != "" {
		t.Errorf("created 22 minutes after an earlier line: claimed by %s %+v", s, e)
	}
	if s, _, _ := findContainer(st, "ddd444"); s != "" {
		t.Errorf("another project in the same folder was claimed by %s", s)
	}
	if s, e, ok := findContainer(st, "eee555"); !ok || s != "" || len(e.Probably) != 0 {
		t.Errorf("unlabelled: %s %+v %v", s, e, ok)
	}
	if _, e, _ := findContainer(st, "fff666"); len(e.Probably) != 1 || e.Probably[0] != "docs" || e.Match != "" {
		t.Errorf("a later container in the folder is only a guess: %+v", e)
	}
}

func TestDockerAbsentMeansNoContainersAndNoError(t *testing.T) {
	containerFixture(t, dockerJSON("aaa111", "db", "postgres", "", dockerAt(0), map[string]string{dockerSessionLabel: "sess-docs"}))
	t.Setenv("PATH", t.TempDir()) // no docker at all
	st, err := procScanNow(procBase.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := findContainer(st, "aaa111"); ok {
		t.Fatal("a container was listed without docker")
	}
}

func TestPsGoldenWithContainers(t *testing.T) {
	ps := dockerJSON("aaa111bbb222", "db", "postgres:16", "0.0.0.0:5432->5432/tcp", dockerAt(time.Minute), map[string]string{dockerSessionLabel: "sess-docs"})
	f := containerFixture(t, ps)
	f.add(101, 100, time.Minute, "node server.js")
	psAt(t, procBase.Add(time.Hour))
	psGolden(t, "ps-containers.golden", psOut(t))
	if raw := psOut(t, "--json"); !contains(raw, `"container": "aaa111bbb222"`) {
		t.Fatalf("json lacks the container id:\n%s", raw)
	}
}
