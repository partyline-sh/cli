// Tests of boundariesview.js without a page, run with `node --test localpage/_boundariesview.test.js`
// (TestLocalPageScripts runs it). The name starts with an underscore so the binary's embed leaves it out.
"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const v = require("./boundariesview.js");

test("tilde", () => {
  assert.equal(v.tilde("/Users/a/work/ledger", "/Users/a"), "~/work/ledger");
  assert.equal(v.tilde("/Users/ab/work", "/Users/a"), "/Users/ab/work");
  assert.equal(v.tilde("/Users/a", "/Users/a"), "~");
  assert.equal(v.tilde("", "/Users/a"), "");
});

test("a boundary's status, as the menu says it", () => {
  assert.deepEqual(v.status({ status: "ok" }), { text: "ok", kind: "ok" });
  assert.deepEqual(v.status({ status: "needs restart", to_restart: 2 }), { text: "needs restart · 2", kind: "warn" });
  assert.deepEqual(v.status({ status: "unknown", to_restart: 1 }), { text: "unknown · restart to check", kind: "warn" });
  assert.deepEqual(v.status({ status: "blocked" }), { text: "blocked", kind: "fail" });
});

test("a session's state and rules", () => {
  assert.equal(v.state("waiting").text, "needs you");
  assert.equal(v.state("active").kind, "work");
  assert.equal(v.state("").text, "-");
  assert.equal(v.state("idle").text, "idle");
  assert.deepEqual(v.rules({ rules: "current" }), { text: "current", kind: "ok" });
  assert.deepEqual(v.rules({ rules: "restart to apply" }), { text: "restart to apply", kind: "warn" });
  assert.deepEqual(v.rules({ rules: "not known" }), { text: "not known", kind: "neutral" });
  assert.equal(v.rules({ rules: "current", outside: true }).kind, "fail");
});

test("a plan's steps: the folder's first, then elsewhere; what it does in a few words", () => {
  const plan = { folder: "/w/notes", steps: [
    { action: "restart", where: "elsewhere" }, { action: "restart", where: "folder" }, { action: "close", where: "folder" }, { action: "leave", where: "elsewhere" }] };
  const groups = v.steps(plan, "here", "there");
  assert.deepEqual(groups.map((g) => g.heading), ["here", "there"]);
  assert.deepEqual(groups[0].steps.map((s) => s.action), ["restart", "close"]);
  assert.equal(v.counts(plan), "adds the folder · restarts 2 · closes 1 · leaves 1");
  assert.equal(v.counts({ steps: [] }), "nothing to do");
  assert.equal(v.acts(plan), true);
  assert.equal(v.acts({ steps: [{ action: "leave" }] }), false, "only leaving is nothing to confirm");
  assert.equal(v.acts({ refused: "codex is not allowed", folder: "/w", steps: [] }), false);
  assert.deepEqual(v.steps({ steps: [] }, "a", "b"), []);
});

test("the list's header line", () => {
  assert.equal(v.meta({ boundaries: [] }), "0 boundaries · 0 folders · 0 sessions inside");
  const other = { pane: "%9" };
  assert.equal(v.meta({ boundaries: [
    { folders: ["/a", "/b"], sessions: [{ pane: "%1", rules: "restart to apply" }], restart_elsewhere: [other] },
    { folders: [], sessions: [{ pane: "%2", rules: "current" }], restart_elsewhere: [other] }] }),
  "2 boundaries · 2 folders · 2 sessions inside · 2 restarts waiting", "a session elsewhere two boundaries name is one restart");
});

test("routes and addresses agree", () => {
  assert.deepEqual(v.route(""), { view: "list", b: "" });
  assert.deepEqual(v.route("?new"), { view: "form", b: "" });
  assert.deepEqual(v.route("?b=%2Fw%2Fledger"), { view: "detail", b: "/w/ledger" });
  assert.deepEqual(v.route("?edit=LEDGER"), { view: "form", b: "LEDGER" });
  for (const [view, b] of [["detail", "/Users/a/work/secure ledger"], ["edit", "name:LEDGER"]]) {
    const back = v.route(v.href(view, b).split("?")[1]);
    assert.equal(back.b, b);
  }
  assert.equal(v.href("list"), "/boundaries");
});

test("Starts on offers only ticked models with no *", () => {
  assert.deepEqual(v.defaults(["acme/secure-*", "acme/secure-large"]), ["", "acme/secure-large"]);
  assert.deepEqual(v.defaults(undefined), [""]);
  assert.deepEqual(v.toggle(["a"], "b"), ["a", "b"]);
  assert.deepEqual(v.toggle(["a", "b"], "a"), ["b"]);
});

test("a refusal's words are shown as they came", () => {
  assert.equal(v.errorText('{"error":"not possible: codex is not allowed in LEDGER"}'), "not possible: codex is not allowed in LEDGER");
  assert.equal(v.errorText("refused: this request needs the page's token"), "refused: this request needs the page's token");
  assert.equal(v.errorText(""), "refused");
  assert.equal(v.allowedText(["claude"], []), "claude on none");
});

test("a hidden folder is one with a part that starts with a dot", () => {
  assert.equal(v.hidden("~/.ssh"), true);
  assert.equal(v.hidden("~/work/.cache/x"), true);
  assert.equal(v.hidden("~/work/notes"), false);
  assert.equal(v.hidden("~/work/../notes"), false);
  assert.equal(v.hidden(""), false);
});
