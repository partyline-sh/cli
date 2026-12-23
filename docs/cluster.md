# Coordinated scheduled jobs

Run one coordinator and one or more separately enrolled worker service accounts. Each service runs in the foreground under your process supervisor. The scheduler operates without tmux or an open browser.

See the [Linux service templates and web setup](cluster/README.md) for an unattended installation.

## Enroll a worker

1. Run `ptln cluster init` on the coordinator. Supervise `ptln cluster serve`. The default listener is `127.0.0.1:7794`.
2. Establish an authenticated private tunnel from the worker to that listener. For SSH, use `ssh -N -L 127.0.0.1:7794:127.0.0.1:7794 coordinator` with a verified host key.
3. Open Machines on the coordinator and choose **Add machine**, or run `ptln cluster invite`. The invitation expires in ten minutes.
4. On the worker, choose **Join as worker** or run `ptln cluster pair http://127.0.0.1:7794 worker-name` and enter the invitation at the prompt.
5. Compare the full worker fingerprint on both machines. Approve the matching pending worker in Machines or run `ptln cluster approve <fingerprint>` on the coordinator.
6. Supervise `ptln cluster worker` under the account that owns the checkout and its engine credentials. To run both services on one computer, use a separate worker account.

On Linux, use a non-root service user with Docker access and set a digest-pinned image with `ptln cluster linux-image <repository@sha256:digest>`. The image must contain Codex, Git, timeout, and any tools used by the job. The included Dockerfile also installs Python, curl and Chromium. The runner requires explicit worktree-write and network capabilities. It refuses full access. Use an API key stored with Codex in the service profile. A ChatGPT subscription login cannot authenticate this runtime. The host sends model requests through a per-run Unix socket that only accepts Responses requests. Commands in the job can consume model usage during that run. The key and Slack credentials stay on the host.

### Keep a schedule and its state on the coordinator

For a job with private history, register its checkout in the dedicated Linux coordinator service profile and leave the job in `local-only` mode. Its Git origin is optional. The coordinator runs the job on its own machine with the same container isolation as a worker. No other worker receives its state or Slack credentials. Distributed assignments still require stateless jobs.

1. Install the runtime and credentials in the coordinator profile. Check that `ptln cluster local-schedules status` reports false. Select the pinned image on this profile. The command to enable scheduling applies to all approved, unpaused local schedules there.
2. Register the checkout by running `ptln jobs` in it with the service profile's HOME. Inspect `ptln jobs show <name>`. A new local repository path has a different job ID and needs new approval. Never copy an approval file.
3. Before moving a live schedule, pause and drain the old job. Check the last delivery receipt. Copy both agent and human state under lock to the new job's state path. Verify the contents and the next slot. Keep the old job paused during activation. Avoid switching during a due slot.
4. Approve the definition under the new profile. Run `ptln cluster local-schedules enable` through the coordinator launcher. Verify one scheduled run and any configured delivery. The coordinator checks every 15 seconds, using its durable schedule and run records. Changing the selected image disables dispatch until explicitly enabled again.
5. To stop new local dispatches, use `ptln cluster local-schedules disable`. This leaves running jobs alone. Before reverting to another host, reconcile any in-flight delivery and transfer the most recent state back. Never enable both schedules at once.

## Manage worker accounts

On the enrolled worker, open Machines with a fresh `ptln web` link and select **Allow remote account management**, or run `ptln cluster accounts allow` as the worker service account. Consent applies to this enrollment and coordinator address. Run `ptln cluster accounts deny` on the worker to withdraw it.

On the coordinator, open a fresh `ptln web` link in a private window. In Machines, expand the online worker and select **Manage accounts**. The worker checks the local Codex and Claude CLI sign-in status and whether a Jev key is stored. Codex accepts device sign-in or an API key. Claude uses a provider link and can accept a callback code. Jev accepts an API key. The status check does not contact Jev or verify account credits.

Each command uses a fresh browser key to encrypt the request for the selected worker. The coordinator relays encrypted requests and responses in memory. The worker invokes the provider CLI under its service account. Sign-in challenges expire after eight minutes and require the initiating web session. Restarting the worker cancels pending sign-ins. An operator can manage accounts within fifteen minutes of signing in to the coordinator.

## Register a schedule

Use identical committed checkouts with matching canonical origin URLs and branches. Set the coordination block in the repository's `.partyline/jobs.yaml`.

```yaml
coordination:
  mode: coordinated
  remote: origin
  ref: main
  tz: UTC
```

Run `ptln jobs` from the checkout on both machines to register it. Review and approve the exact definition on the coordinator and each eligible worker with `ptln jobs approve <job>`. The supported workload is a scheduled stateless Codex job with `write-worktree` and `network` capabilities. A modified prompt, job definition, checkout branch or base commit can prevent a claim. The machine’s own boundary and engine checks still apply.

The coordinator records one task per project, job and UTC slot. A worker holds one task at a time. The coordinator retains the assignment across disconnects and restarts. A running engine can finish locally. The worker needs a fresh response from the coordinator before starting the job’s configured delivery. The destination receipt stays with the run. Inspect the status with `ptln cluster status` or Machines.

### Require browser verification

Add these fields to the job and commit the check script in the same repository.

```yaml
browser: required
browser-check: scripts/verify-browser.sh
```

Set `PARTYLINE_TEST_CHROME` to an absolute path to a dedicated Chromium or Chrome for Testing executable. On macOS, set it in the worker service environment. On Linux/amd64, set it in the worker’s digest-pinned image. The [sample Dockerfile](../scripts/cluster-image.Dockerfile) includes Chromium, its runtime libraries and fonts, and the fixture utilities. Select a locally available image digest with `ptln cluster linux-image <repository@sha256:digest>`.

For Docker 29.2.1 on Linux/amd64, generate the tested browser seccomp profile from Moby’s pinned default and install it under the worker’s service home after pairing. Run this from the Partyline checkout under the worker account.

```sh
curl -fsSL https://raw.githubusercontent.com/moby/profiles/seccomp/v0.1.0/seccomp/default.json |
  python3 scripts/cluster-image-seccomp.py > "$HOME/.partyline/cluster/browser-seccomp.json"
```

Only the browser probe and verifier use this profile. Chromium runs under the non-root worker UID with a read-only container root, dropped capabilities and writable `/tmp` for its session. The worker renders a fixture, exercises a JavaScript interaction and captures a screenshot before advertising browser readiness. On Linux it also checks Chromium’s diagnostics for the namespace sandbox and Seccomp-BPF. A web-service browser check alone does not qualify a worker.

The approved script runs with `/bin/sh` in the job worktree after the engine reports success. Use `PARTYLINE_TEST_CHROME` to drive the application under test. Exit successfully and print `PTLN_BROWSER_VERIFIED` on its own line after the browser assertions pass. A skipped check, missing receipt or failing test suppresses delivery and records the failure in the job run. Changing the script requires approval on the coordinator and worker again.

## Reconcile an interrupted assignment

An uncertain start, surviving process or interrupted delivery keeps the assignment on its worker. Check the local run, any surviving container and the destination’s actual receipt. Stop the worker service. For an unverified stop, use the existing `ptln jobs accept <run-id>` only after confirming execution has ended.

Run `ptln cluster reconcile <task-id> <delivery>` on that worker and restart its service. The allowed dispositions are `delivered`, `failed`, `partial`, `skipped` and `unknown`. This command records your disposition without issuing a new post. A worker with an unresolved assignment cannot be removed.

## Usage

A completed coordinated run reports its four token classes or records missing usage. Run `ptln cluster sync-usage` to share complete indexed usage generations, or supervise `ptln cluster worker --share-usage` for five-minute updates. Sync includes worker identity, engine, model, role, calendar day, UTC offset, token classes and missing counts. The coordinator receives opaque source IDs. A source seen from several workers retains its first reporting origin. Untitled histories without portable identity are scoped to their worker.

The authenticated coordinator page exposes `/api/machines/usage?from=YYYY-MM-DD&to=YYYY-MM-DD`. The inclusive dates refer to each source’s recorded calendar day. The separate coordinated-run total in Usage can overlap the shared usage index.

## Recovery

Back up the coordinator’s `~/.partyline/cluster` directory with the service stopped, or use SQLite’s online backup facility. Keep the worker’s enrollment file and journals private. Restoring a coordinator backup behind the latest delivery receipts requires reconciling each worker’s local evidence before restarting scheduling.

## Dispatch a loop or batch

Use an enrolled worker that has a local Git checkout at the approved commit, tmux, the configured builder and reviewers, and a supported loop check sandbox. A remote loop uses the normal batch builders, including for a single brief. Its detached session and Git branch are local to that worker. Normal review, acceptance and dispute handling apply.

Prepare one JSON manifest on both machines. The project is the canonical origin identity, the branch is a new local branch, and the base is the full commit ID. Each brief is its full Markdown text, including its acceptance commands. Supply the full loop configuration with explicit builders and reviewers. For example, from the matching checkout:

```sh
jq -n --rawfile brief brief.md --arg base "$(git rev-parse HEAD)" \
  '{project:"github.com/team/project", branch:"feature/csv-export", base:$base,
    briefs:[$brief], checks:["go test ./..."],
    config:{mode:"standard",builder:"codex",reviewers:[["claude"]],failover:false}}' > loop.json
```

1. Review the manifest on the worker. Run `ptln cluster loop approve /path/to/checkout loop.json`. This stores the manifest and prints its digest. The source checkout stays on its original branch. When the service sets `PARTYLINE_SERVICE_ROOT`, its checkout, Git common directory and worktrees must resolve beneath that directory.
2. On the coordinator run `ptln cluster loop queue <worker-fingerprint> loop.json`. The printed task ID identifies the branch reservation. Only the named worker offering the exact manifest can claim it. Other reservations for that project and branch must wait until this one ends. For a batch, put the briefs in execution order in the same manifest.
3. Inspect the reservation with `ptln cluster status`. On the worker, `~/.partyline/cluster/loop-attempts/<task-id>/session.json` identifies the local batch, first loop and checkout. Use `ptln loop batch status <batch-id>` for its steps and `session.log` beside the journal for bootstrap errors. The worker starts from a fresh checkout in `~/cluster-worktrees/<task-id>`. Reviewed commits stay on its local branch. Publish them through your normal repository workflow.

A blocking finding in the initial review ends the run and preserves the finding on the worker. Reconcile the assignment, then approve and queue a corrected manifest with a new branch. A new manifest is also required to edit a brief, checks or model configuration.

A worker approval can be withdrawn with `ptln cluster loop revoke <digest>`. Cancel a pending reservation on the coordinator with `ptln cluster loop cancel <task-id>`. An assigned branch stays reserved across disconnects and restarts. If the worker loses the start or a writer stops unexpectedly, inspect the session, loops, worktree and contractors on the original worker. Stop outstanding work and the polling service. After verifying that all writers have stopped, run `ptln cluster loop reconcile <task-id> --writers-stopped` there and restart the worker to acknowledge the disposition. A confirmed success or reconciliation makes the worktree eligible for normal cleanup once its change is merged and the tree is clean and idle.

### A completed assignment missing after restoration

Stop scheduling and worker polling before restoring the database. Check the worker’s saved assignment, local run, external delivery receipts and current coordinator state. If the old worker has a completed receipt but the restored coordinator lacks that assignment, copy the worker’s private `~/.partyline/cluster/assignment.json` through an authenticated channel. Do not copy the enrollment key. Run the following under the restored coordinator profile only after confirming the task ID, original worker fingerprint and disposition.

```sh
ptln cluster restore-receipt TASK_ID WORKER_FINGERPRINT < assignment.json
```

The command records the terminal outcome and metrics without reissuing the work. It refuses a conflicting claim or changed receipt. Restart the worker to replay its original receipt and clear its local journal after acknowledgement. For an unresolved send or a surviving writer, use the reconciliation procedure instead.
