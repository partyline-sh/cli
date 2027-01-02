# Running Partyline independently of a terminal

Use a dedicated, always-on coordinator and a separate worker account or machine. An installation has one role. A systemd user service keeps running without a Partyline client. Check that the account's user manager stays up after sign-out. These examples expect a matching build at `~/.local/bin/ptln` on both hosts.

## Choose storage before pairing

Machines offers a Linux storage command builder. Supply a real mount point and a private absolute directory on it. The installer refuses symlinks, missing mounts and profiles on a different device. Use one service account per trust boundary. Separate profiles under a single account isolate settings and files by convention. They do not isolate mutually untrusted users.

From the checkout with a Linux build in the current directory, set the following variables. Use a new directory for the first installation.

```sh
volume=/mnt/data
root=/mnt/data/ptln-$(id -un)
mountpoint -q "$volume" || exit 1
mkdir -m 700 "$root" && mkdir -m 700 "$root/bin" || exit 1
install -m 700 ptln scripts/cluster-service "$root/bin/"
coordinator() { "$root/bin/cluster-service" run coordinator "$volume" "$root" "$@"; }
worker() { "$root/bin/cluster-service" run worker "$volume" "$root" "$@"; }
```

Use these functions for every profile command, including web, jobs, cluster, loop and provider setup. Use absolute file paths. Commands start in the profile’s repos folder. The launcher places state, Git worktrees, scratch space, caches, tmux sockets and temporary files under the selected profile. Docker uses its own daemon storage. Verify that separately. The service manager keeps unit files and logs in its own locations.

1. Initialize the coordinator with `coordinator cluster init` or open Machines from its profile and choose **Set up coordinator**.
2. Install the coordinator service below. The listener is on 127.0.0.1 port 7794. Use an existing private HTTPS reverse proxy with a certificate trusted by the worker, or a persistent private tunnel on the worker. Keep the local web app private. The coordinator address must remain reachable when the laptop is off.
3. In Machines, select **Add machine**. On the worker, choose **Join as worker** and enter the coordinator URL, name and invitation. Alternatively use `worker cluster pair URL NAME` and enter the invitation at the prompt. Compare the fingerprint on both ends before approving. A failure to connect does not prove that the coordinator rejected the invitation. Retry on the same worker with the same details.
4. Register the same canonical Git project on both machines. Use a clean checkout on the same branch and commit, matching job definitions and separate local approvals. Select a stateless scheduled job with coordinated mode, origin, branch and timezone. Confirm the intended engine, delivery destination and service identity on the worker. Do the first run with a test destination.
5. On Linux, configure a digest-pinned image and a service-local Codex API key. For stateful jobs use the [coordinator-local schedule setup](../cluster.md#keep-a-schedule-and-its-state-on-the-coordinator).
6. Start the worker service. Inspect Machines and `coordinator cluster status` for the heartbeat and assignment. Confirm one delivery at the destination. Stop the interactive client and verify another test slot before scheduling real work.

## User services on Linux

Run only the block for this account's role from the repository root. Verify the unit and executable before enabling it.

```sh
"$root/bin/cluster-service" install coordinator "$volume" "$root"
systemctl --user enable --now partyline-coordinator.service
```

```sh
"$root/bin/cluster-service" install worker "$volume" "$root"
systemctl --user enable --now partyline-worker.service
```

The worker unit leaves detached supervisors alive when the polling process stops. Drain before maintenance and check for any outstanding execution or notification before stopping the service. Stopping a service does not revoke the worker. Remove it from Machines after it drains. Use `systemctl --user disable --now` with the corresponding unit to disable automatic startup.

## What gets shared

Coordinated receipts include outcomes, delivery state and reported token counts. Enable **Share worker health** in Settings for aggregate open and paused loop counts, the latest web-service browser test and cleanup failures. This setting does not grant remote control of loops. A browser test on the web host does not qualify a container for a particular loop.

Run `worker cluster sync-usage` on a paired worker to share historical usage aggregates once. For recurring export append `--share-usage` to the generated worker command via a systemd override. Reports include local dates, offsets, engine, model, work type, token counts and source identifiers derived from hashes. Worker totals and coordinated job receipts overlap. Never add them together. Disabling sharing stops future exports. It does not erase earlier reports.

## Failure handling

An offline worker can still own work. Check the original worker and destination before intervening. An unresolved send must be reconciled before trying again. Do not delete assignment state to force another run. A partial result needs a check of which parts arrived. Terminal sessions, arbitrary loop briefs, OAuth caches and provider secrets are not transferred through the scheduler.

## Private web console

From a machine with an existing SSH host alias, run the helper below. Supply the mount point and root used when installing the service. It forwards one loopback port and prints a private sign-in link. Keep the terminal open while using the link. Closing the tunnel leaves both service units running.

```sh
scripts/cluster-console HOST /mnt/data /mnt/data/partyline coordinator 57914
scripts/cluster-console HOST /mnt/data /mnt/data/partyline worker 57915
```

Open the worker link first to opt into remote account management if desired. Then use **Machines → Manage accounts** in the coordinator. Use separate private browser sessions for separate profiles, since cookies for the same host can overlap across ports. The links grant local administrative access and should stay out of chat, logs and screenshots.

## Storage and cleanup

A headless worker checks temporary folders at startup and every minute independently of the interactive watcher. The two processes serialize cleanup passes. A new loop gets a one-minute grace period. Active loops, paused loops and live contractors retain their scratch data. A failed loop keeps scratch for 24 hours. A folder owned by a dead helper becomes eligible after two hours. The hourly Git worktree sweep keeps unmerged work, changes, unique ignored configuration, active sessions and unresolved cluster assignments. Review retained work before deleting anything manually.

The 15 GB free-space check covers checkout, state and temporary volumes before the next round. It does not reserve storage during a build. Container images, persistent logs, unmerged branches and artifacts can continue growing. Inspect the two cleanup timestamps and counts in Machines. An empty pass does not imply an empty disk.
