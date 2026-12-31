#!/usr/bin/env python3
"""Summarise a `go test -json` stream: failed tests with their output, and tests that started
but never finished (the run ended while they were running). Used by the release gate."""
import json, sys

started, done, output, failed = {}, set(), {}, []
for line in open(sys.argv[1], errors="replace"):
    try:
        e = json.loads(line)
    except ValueError:
        print(line.rstrip())  # not JSON: build errors and stray output
        continue
    key = (e.get("Package", ""), e.get("Test", ""))
    action = e.get("Action")
    if action == "run":
        started[key] = True
    elif action == "output":
        output.setdefault(key, []).append(e.get("Output", ""))
    elif action in ("pass", "fail", "skip"):
        done.add(key)
        if action == "fail":
            failed.append(key)

for pkg, test in failed:
    print(f"--- FAIL {pkg} {test}")
    print("".join(output.get((pkg, test), [])[-40:]), end="")
unfinished = [k for k in started if k not in done]
for pkg, test in unfinished:
    print(f"--- UNFINISHED {pkg} {test} (the run ended while it was running)")
    print("".join(output.get((pkg, test), [])[-40:]), end="")
if not failed and not unfinished:
    print("no failed or unfinished test in the stream; the last lines were:")
    for key in list(output)[-3:]:
        print("".join(output[key][-10:]), end="")
