package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

func TestClusterModelKeyRequiresLocalAPIKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("OPENAI_API_KEY", "")
	for _, login := range []string{`{"auth_mode":"chatgpt","tokens":{"access_token":"fixture"}}`, `{"auth_mode":"chatgpt","OPENAI_API_KEY":"stale"}`, `{}`} {
		jobsTestWrite(t, filepath.Join(home, "auth.json"), login)
		if _, err := clusterModelKey(home); err != errClusterLinuxCredentials {
			t.Fatalf("unexpected result for non-API-key login: %v", err)
		}
	}
	jobsTestWrite(t, filepath.Join(home, "auth.json"), `{"auth_mode":"apikey","OPENAI_API_KEY":"file-fixture"}`)
	key, err := clusterModelKey(home)
	if err != nil || key != "file-fixture" {
		t.Fatal("worker file login unavailable")
	}
	t.Setenv("OPENAI_API_KEY", "env-fixture")
	key, err = clusterModelKey(home)
	if err != nil || key != "env-fixture" {
		t.Fatal("worker environment key unavailable")
	}
}

func TestClusterModelBrokerPinsUpstream(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.String() != "/fixed" || r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("OpenAI-Project") != "" {
			t.Error("broker did not enforce upstream request")
		}
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Secret-Fixture", "omitted")
		switch string(b) {
		case "leaked-upstream-error":
			http.Error(w, "Invalid API key: "+r.Header.Get("Authorization"), http.StatusUnauthorized)
		case "redirect":
			http.Redirect(w, r, "https://example.invalid", http.StatusTemporaryRedirect)
		case "response":
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: fixture\n\n")
		default:
			t.Errorf("unexpected upstream body %q", b)
		}
	}))
	defer up.Close()
	target, _ := url.Parse(up.URL + "/fixed")
	handler := clusterModelHandler("fixture", target, up.Client().Transport)
	for _, pair := range [][]string{{"GET", "/v1/responses"}, {"POST", "/v1/responses?url=other"}, {"POST", "/v1/responses/anything"}, {"CONNECT", "/v1/responses"}, {"POST", "http://example.invalid/v1/responses"}} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(pair[0], pair[1], nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("broker accepted %v", pair)
		}
	}
	for _, body := range []string{"response", "redirect", "leaked-upstream-error"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer untrusted")
		r.Header.Set("Cookie", "broken")
		r.Header.Set("OpenAI-Project", "untrusted")
		handler.ServeHTTP(w, r)
		if w.Header().Get("Secret-Fixture") != "" {
			t.Fatal("upstream headers copied")
		}
		if body == "leaked-upstream-error" && (w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "fixture")) {
			t.Fatal("upstream authentication error exposed credential")
		}
		if body == "redirect" && w.Code != 502 {
			t.Fatal("redirect accepted")
		}
		if body == "response" && (w.Code != 200 || w.Body.String() != "data: fixture\n\n") {
			t.Fatalf("unexpected response %d %q", w.Code, w.Body.String())
		}
	}
}

func TestClusterModelSocketLifetime(t *testing.T) {
	sock, stop, err := clusterStartModelBroker("fixture", time.Now().Add(500*time.Millisecond))
	jobsTestOK(t, err)
	defer stop()
	fi, err := os.Stat(sock)
	jobsTestOK(t, err)
	if fi.Mode().Perm() != 0600 || fi.Mode()&os.ModeSocket == 0 {
		t.Fatal("unexpected socket permissions")
	}
	c, err := net.Dial("unix", sock)
	jobsTestOK(t, err)
	c.Close()
	until := time.Now().Add(3 * time.Second)
	for {
		c, err = net.Dial("unix", sock)
		if err != nil {
			break
		}
		c.Close()
		if time.Now().After(until) {
			t.Fatal("broker outlived deadline")
		}
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	if _, err := os.Stat(filepath.Dir(sock)); !os.IsNotExist(err) {
		t.Fatal("broker socket directory survived cleanup")
	}
}

// Run with a Linux ptln binary and the installed image. The engine has no
// external network, and the broker's only upstream is an in-process fixture.
func TestClusterModelOfflineContainer(t *testing.T) {
	image, binary := os.Getenv("PTLN_TEST_CLUSTER_IMAGE"), os.Getenv("PTLN_TEST_CLUSTER_BINARY")
	if image == "" || binary == "" {
		t.Skip("requires a Linux ptln binary and a local digest-pinned image")
	}
	if !clusterImageDigest.MatchString(image) || !filepath.IsAbs(binary) {
		t.Fatal("invalid image or binary")
	}
	const hostSecret = "fixture-worker-credential-never-in-job"
	t.Setenv("OPENAI_API_KEY", hostSecret)
	t.Setenv("CODEX_HOME", t.TempDir())
	dir, err := filepath.EvalSymlinks(t.TempDir())
	jobsTestOK(t, err)
	repo := jobsTestRepo(t)
	jobsTestOK(t, exec.Command("git", "-C", repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "fixture").Run())
	headBytes, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	jobsTestOK(t, err)
	head := strings.TrimSpace(string(headBytes))
	jobsTestOK(t, clusterGitSnapshot(t.Context(), dir, repo, head))
	work, result, config := filepath.Join(dir, "work"), filepath.Join(dir, "result"), filepath.Join(dir, "client")
	for _, path := range []string{work, result, config} {
		jobsTestOK(t, os.Mkdir(path, 0700))
	}
	jobsTestWrite(t, filepath.Join(work, ".git"), "fixture")
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-offline" {
			t.Error("missing fixture authentication")
		}
		item := `{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_fixture","role":"assistant","content":[{"type":"output_text","text":"PTLN_MODEL_FIXTURE_OK"}]}}`
		if calls.Add(1) == 1 {
			item = `{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","call_id":"call_fixture","id":"fc_fixture","name":"exec_command","arguments":"{\"cmd\":\"ptln jobs done --status succeeded --summary verified\"}"}}`
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, v := range []string{
			`{"type":"response.created","response":{"id":"resp_fixture","status":"in_progress","output":[]}}`,
			item,
			`{"type":"response.completed","response":{"id":"resp_fixture","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", v)
		}
	}))
	defer up.Close()
	fixed, err := url.Parse(up.URL + "/fixture")
	jobsTestOK(t, err)
	deadline := time.Now().Add(2 * time.Minute)
	socket, stop, err := clusterServeModelSocket(clusterModelHandler("fixture-offline", fixed, up.Client().Transport), deadline)
	jobsTestOK(t, err)
	defer stop()
	d := jobs.Definition{Job: jobsTestJob("broker-smoke")}
	d.Job.Capabilities = []jobs.Capability{jobs.CapWriteWorktree, jobs.CapNetwork}
	d.Job.Model = "gpt-5.2"
	engine, err := jobsEngineArgs(d)
	jobsTestOK(t, err)
	if engine.Env != nil || strings.Contains(strings.Join(engine.Args, " "), hostSecret) {
		t.Fatal("persisted engine launch includes supervisor environment")
	}
	run := jobs.Run{ID: jobsRandomID(), ClusterTask: "fixture", ResultDir: result}
	l := jobsLaunch{Worktree: work, Engine: "codex", Args: engine.Args, ClusterImage: image, Deadline: deadline}
	args, err := clusterContainerArgs(config, dir, run, l, os.Getuid(), os.Getgid(), binary)
	jobsTestOK(t, err)
	args = clusterModelContainerArgs(args, socket)
	args[slices.Index(args, "--network=bridge")] = "--network=none"
	docker, err := dockerBinary()
	jobsTestOK(t, err)
	env, err := clusterDockerEnv(docker)
	jobsTestOK(t, err)
	if strings.Contains(strings.Join(append(slices.Clone(args), env...), "\n"), hostSecret) {
		t.Fatal("Docker launch inherited a worker credential")
	}
	defer func() { jobsTestOK(t, clusterRemoveContainer(docker, config, dir, run.ID, env, false)) }()
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, docker, args...)
	cmd.Env = append(env, "PTLN_JOB_TOKEN=fixture", "PTLN_JOB_RESULT_DIR="+result)
	cmd.Stdin = strings.NewReader("Offline transport fixture.")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PTLN_MODEL_FIXTURE_OK") {
		t.Fatalf("offline Codex run: %v\n%s", err, out)
	}
	var receipt jobs.Result
	jobsTestOK(t, readJobsJSON(filepath.Join(result, "result.json"), &receipt))
	if calls.Load() < 2 || receipt.Status != jobs.Succeeded || receipt.Token != "fixture" || receipt.Summary != "verified" {
		t.Fatal("Codex shell did not record the job result")
	}
}
