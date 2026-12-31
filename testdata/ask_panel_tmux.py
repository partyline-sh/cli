"""Exercise a stdio MCP client and an attached, disposable tmux terminal."""
import fcntl
import json
import os
import pty
import queue
import struct
import subprocess
import sys
import tempfile
import termios
import threading
import time

binary = sys.argv[1]
sock = "ptln-ask-test-" + str(os.getpid())
root = tempfile.TemporaryDirectory()
env = dict(os.environ, HOME=root.name, TERM="xterm-256color",
           PARTYLINE_PANEL_TEST_HELPER="1", PARTYLINE_TMUX_SOCKET=sock, DO_NOT_TRACK="1")
env.pop("TMUX", None)
env.pop("TMUX_PANE", None)


def tmux(*args):
    return subprocess.check_output(["tmux", "-L", sock, *args], env=env, text=True).strip()


def wait(pred, description, timeout=12):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        if pred():
            return
        time.sleep(.05)
    raise AssertionError(description)


def send(value):
    server.stdin.write(json.dumps(dict(jsonrpc="2.0", **value)) + "\n")
    server.stdin.flush()


def ask(i, text):
    send(dict(id=i, method="tools/call", params=dict(name="ask", arguments=dict(
        kind="choices", question=text, choices=["First", "Second"]))))


def result(i, expected):
    r = responses.get(timeout=8)
    assert r["id"] == i and r["result"]["content"][0]["text"] == expected, r


def mark():
    return tmux("display-message", "-p", "-t", pane, "#{@ptln_ask}")


def visible(text):
    return text.encode() in screen


def consume():
    while True:
        try:
            data = os.read(master, 65536)
        except OSError:
            break
        if not data:
            break
        screen.extend(data)
        # A terminal responds to a cursor position query.
        if b"\x1b[6n" in data:
            os.write(master, b"\x1b[1;1R")


server = client = None
master = None
try:
    pane = tmux("-f", "/dev/null", "new-session", "-d", "-P", "-F", "#{pane_id}",
                "-s", "ptln", "-n", "asking", "sleep", "180")
    other = tmux("new-window", "-P", "-F", "#{pane_id}", "-t", "ptln", "-n", "other", "sleep", "180")
    master, slave = pty.openpty()
    fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 36, 110, 0, 0))
    client = subprocess.Popen(["tmux", "-L", sock, "attach-session", "-t", "ptln"],
                              env=env, stdin=slave, stdout=slave, stderr=slave)
    os.close(slave)
    screen = bytearray()
    threading.Thread(target=consume, daemon=True).start()
    wait(lambda: tmux("list-clients", "-F", "#{pane_id}") == other, "attach background")
    server = subprocess.Popen([binary, "mcp", pane, sock], env=env, text=True,
                              stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    responses = queue.Queue()

    def read_responses():
        for line in server.stdout:
            r = json.loads(line)
            if "id" in r:
                responses.put(r)

    threading.Thread(target=read_responses, daemon=True).start()
    send(dict(id=1, method="initialize", params=dict(protocolVersion="2025-03-26",
              capabilities={}, clientInfo=dict(name="panel-test", version="1"))))
    assert responses.get(timeout=5)["result"]["serverInfo"]["name"] == "partyline"
    send(dict(method="notifications/initialized"))
    send(dict(id=2, method="tools/list"))
    assert [t["name"] for t in responses.get(timeout=5)["result"]["tools"]] == ["ask", "show"]
    ask(3, "Primary question")
    wait(lambda: mark() == "1", "background tab marked")
    time.sleep(3.2)
    assert not visible("Primary question"), "opened over a background tab"
    os.write(master, b"x")
    tmux("select-window", "-t", pane)
    # Send a key as the user focuses the asking window, then keep typing.
    for _ in range(5):
        os.write(master, b"x")
        time.sleep(.4)
        assert not visible("Primary question"), "interrupted typing"
    wait(lambda: visible("Primary question"), "panel after idle")
    ask(4, "Queued question")
    time.sleep(.6)
    assert not visible("Queued question"), "second ask displaced the first"
    os.write(master, b"2")
    result(3, "Second")
    wait(lambda: visible("Queued question"), "queued panel")
    os.write(master, b"\x1b")
    result(4, "no answer, ask in chat")
    wait(lambda: mark() == "", "pending marker cleared")
    tmux("select-window", "-t", other)
    def show(i, **args):
        send(dict(id=i, method="tools/call", params=dict(name="show", arguments=args)))
    show(6, kind="text", text="Register receipt")
    result(6, "queued")
    assert mark() == ""
    tmux("select-window", "-t", pane)
    wait(lambda: visible("Register receipt"), "view-only preview")
    show(7, kind="diff", text="+New receipt", wants_approval=True)
    wait(lambda: mark() == "1", "review behind preview marked")
    os.write(master, b"\r")
    wait(lambda: visible("New receipt"), "diff review")
    for key in [b"c", b"o", b"k", b"\r", b"\r"]:
        os.write(master, key)
        time.sleep(.08)
    result(7, '{"decision":"approved","comment":"ok"}')
    wait(lambda: mark() == "", "review marker cleared")
    ask(5, "Session exiting")
    wait(lambda: visible("Session exiting"), "third panel")
    tmux("kill-pane", "-t", pane)
    result(5, "no answer, ask in chat")
    server.stdin.close()
    assert server.wait(timeout=5) == 0
finally:
    if server and server.poll() is None:
        server.kill()
        server.wait()
    subprocess.run(["tmux", "-L", sock, "kill-server"], env=env, capture_output=True)
    if client:
        client.wait(timeout=5)
    if master is not None:
        os.close(master)
    root.cleanup()
