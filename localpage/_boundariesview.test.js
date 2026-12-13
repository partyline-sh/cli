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

test("rule summary distinguishes any modes from blocked lists", () => {
  const b = { engines: [], models: [], mcp: [], default_model: "" };
  assert.deepEqual(v.ruleSummary(b), { engines: "none", models: "none", starts: "Require a model at launch", mcp: "partyline (always)" });
  assert.deepEqual(v.ruleSummary({ ...b, engines_mode: "any", models_mode: "any", mcp_mode: "any" }),
    { engines: "any engine (boundary-capable only)", models: "any model", starts: "engine's own default", mcp: "not limited" });
  assert.equal(v.ruleSummary({ ...b, models_mode: "any", default_model: "x/one" }).starts, "x/one");
});

test("list and detail render any modes and blocked legacy lists", async () => {
  const vm = require("node:vm");
  const fs = require("node:fs");
  for (const any of [false, true]) {
    const nodes = new Map(), events = {};
    function el(tag, attrs = {}, ...children) {
      return {
        tag, attrs, children, textContent: attrs.text || "", value: attrs.value || "", options: [],
        append(...items) { this.children.push(...items); },
        replaceChildren(...items) { this.children = items; },
        addEventListener() {}
      };
    }
    const byId = (id) => { if (!nodes.has(id)) nodes.set(id, el("div")); return nodes.get(id); };
    const b = { key: "/work/folder", name: "folder", engines: [], models: [], mcp: [], folders: [],
      sessions: [], restart_elsewhere: [], status: any ? "ok" : "blocked",
      engines_mode: any ? "any" : "list", models_mode: any ? "any" : "list" };
    const document = { getElementById: byId, addEventListener: (name, fn) => { events[name] = fn; } };
    const PL = { el, nav() {}, notice(message) { assert.equal(message, ""); }, complete() {}, segmented() {},
      tag: (text) => el("span", { text }), empty: (text) => el("div", { text }),
      kv: (rows) => el("dl", {}, ...rows.flat()),
      get: async (url) => url === "/api/boundaries" ?
        { home: "/home", boundaries: [b], outside: [], off: [], limits: [] } :
        { home: "/home", boundary: b, candidates: [] } };
    const context = vm.createContext({ window: { partylineBoundariesView: v }, PL, document,
      location: { search: "" }, sessionStorage: { getItem() { return null; }, removeItem() {} }, setInterval() {} });
    for (const file of ["boundaries.js", "boundarydetail.js"])
      vm.runInContext(fs.readFileSync(require.resolve("./" + file), "utf8"), context);
    await events.DOMContentLoaded();
    function text(node) {
      if (node == null) return "";
      return typeof node === "string" ? node : node.textContent + (node.children || []).map(text).join(" ");
    }
    const row = text(byId("list-rows"));
    assert.ok(row.includes(any ? "any engine" : "none"), row);
    assert.ok(row.includes(any ? "any model" : "none"), row);
    await context.window.partylineBoundaries.detail(b.key, {});
    const header = byId("meta").textContent;
    assert.ok(header.includes(any ? "any engine" : "none"), header);
    assert.ok(header.includes(any ? "any model" : "none"), header);
  }
});
