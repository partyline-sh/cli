#!/usr/bin/env python3
"""Generate the browser container profile for Linux/amd64 Docker 29.2.1.

curl -fsSL https://raw.githubusercontent.com/moby/profiles/seccomp/v0.1.0/seccomp/default.json |
  python3 scripts/cluster-image-seccomp.py > browser-seccomp.json
Install it as ~/.partyline/cluster/browser-seccomp.json on the worker.
For the offline test, set PTLN_TEST_CLUSTER_BROWSER_SECCOMP to its absolute
path and PTLN_TEST_CLUSTER_IMAGE to the cached repository@sha256 digest, then run
go test . -run '^TestClusterLinuxSandboxedBrowserImage$' -count=1 -v
"""
import hashlib
import json
import sys

baseline = sys.stdin.buffer.read()
if hashlib.sha256(baseline).hexdigest() != "01536f1d1df938ae611eba20d6349e0de7a99b6ecdee1549427a0b01b8301e28":
    sys.exit("Expected Moby seccomp v0.1.0 default.json used by Docker 29.2.1")

profile = json.loads(baseline)
new_user, new_pid, new_net, sigchld = 0x10000000, 0x20000000, 0x40000000, 17


def allow(name, flags=None):
    rule = {"names": [name], "action": "SCMP_ACT_ALLOW"}
    if flags is not None:
        rule["args"] = [{"index": 0, "value": flags, "op": "SCMP_CMP_EQ"}]
    profile["syscalls"].append(rule)


# Chromium checks user namespace support, creates the isolated zygote, and
# forks renderers into nested PID namespaces. It chroots inside its namespace.
for flags in (new_user, new_pid, new_user | new_pid | new_net):
    allow("clone", flags | sigchld)
allow("unshare", new_user)
allow("chroot")
json.dump(profile, sys.stdout, indent=2)
print()
