"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const path = require("node:path");
const control = require("./control.js");

test("links stay on the local listener and missing timestamps stay unknown", () => {
  assert.equal(control.localHref("/jobs?job=sample"), "/jobs?job=sample");
  for (const value of ["//elsewhere", "/\\elsewhere", "https://elsewhere", "javascript:run", " /jobs", "/\n/jobs"]) {
    assert.equal(control.localHref(value), "");
  }
  assert.equal(control.millis(""), null);
  assert.equal(control.millis("0001-01-01T00:00:00Z"), null);
  assert.equal(control.millis("2026-12-13T12:00:00Z"), Date.UTC(2026, 11, 13, 12));
});

class FixtureNode {
  constructor(tag, attrs, children) {
    this.tag = tag;
    this.attrs = attrs || {};
    this.items = [];
    this.events = {};
    this.value = this.attrs.value;
    this.disabled = this.attrs.disabled || false;
    this.append(...children);
  }
  get text() { return [this.attrs.text, ...this.items.map((item) => typeof item === "object" ? item.text : item)].join(" "); }
  set textContent(text) { this.attrs.text = text; this.items = []; }
  append(...items) { this.items.push(...items.filter((item) => item !== null && item !== undefined)); }
  replaceChildren(...items) { this.items = []; this.append(...items); }
  prepend(...items) { this.items.unshift(...items); }
  get childElementCount() { return this.items.filter((item) => typeof item === "object").length; }
  addEventListener(event, run) { this.events[event] = run; }
  setAttribute(name, value) { this.attrs[name] = value; }
  removeAttribute(name) { delete this.attrs[name]; }
  contains() { return false; }
  querySelector() { return null; }
  querySelectorAll() { return []; }
  find(predicate) {
    return this.walk().find(predicate);
  }
  walk() {
    return [this, ...this.items.flatMap((item) => item instanceof FixtureNode ? item.walk() : [])];
  }
}

function fixture(route, query = "") {
  const ids = Object.fromEntries(["content", "refresh", "context", "title"].map((id) => [id, new FixtureNode("div", {}, [])]));
  const el = (tag, attrs, ...children) => new FixtureNode(tag, attrs, children);
  const fresh = Object.assign(() => {}, { pause: () => {} });
  const window = vm.createContext({
    URL, URLSearchParams, setInterval: () => {},
    location: { pathname: route, search: query },
    document: {
      getElementById: (id) => id === "control-svg-seed" ? { namespaceURI: "svg" } : ids[id],
      addEventListener: () => {},
      createElementNS: (_, tag) => el(tag, {}),
      querySelector: () => null,
    },
    PL: {
      el, freshness: () => fresh, nav: () => {}, notice: () => {}, ago: () => "4m",
      empty: (title, body) => el("div", { text: title }, body),
      tag: (text, tone) => el("span", { text, class: tone }),
    },
  });
  for (const name of ["control", "control-work", "control-machines", "control-settings", "control-previews", "control-sessions"]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, name + ".js"), "utf8"), window);
  }
  return { window, C: window.Control, target: ids.content };
}

test("overview keeps blocked work ahead of running and finished work", () => {
  const { C } = fixture("/overview");
  const result = C.overview.render({
    attention: [{ title: "Needs sign-in", reason: "Provider access denied", host: "Example host", href: "/jobs?job=mail" }],
    running: [{ title: "Reviewing", host: "Mini", phase: "Review", started_at: "2026-12-13T12:00:00Z" }],
    recent: [{ title: "Published", href: "//outside" }],
  });
  assert.equal(result.items[0].attrs.id, "attention");
  assert.match(result.text, /Needs sign-in.*Provider access denied.*Example host.*Reviewing.*Mini.*4m.*Published/);
  assert.deepEqual(result.walk().filter((node) => node.tag === "a").map((node) => node.attrs.href), ["/jobs?job=mail", "/"]);
});

test("a newer refresh wins even when an older request resolves last", async () => {
  const { window, C, target } = fixture("/overview");
  const pending = [];
  window.PL.get = () => new Promise((resolve) => pending.push(resolve));
  const older = C.refresh();
  const newer = C.refresh(false, true);
  pending[1]({ running: [{ title: "Current response" }] });
  await newer;
  pending[0]({ running: [{ title: "Stale response" }] });
  await older;
  assert.match(target.text, /Current response/);
  assert.doesNotMatch(target.text, /Stale response/);
});

test("machines retain offline workers and show unknown storage independently of zero", () => {
  const { C } = fixture("/machines");
  const view = C.machines.render({
    role: "coordinator", name: "Example host", machines: [
      { id: "mini", name: "Mini", state: "ready", online: false, active: 0 },
      { id: "laptop", name: "Laptop", state: "ready", online: true, availableBytes: 0, active: 0 },
    ], health: { disk: { free_bytes: 2048, removed: 0 }, browser: { state: "unavailable" } },
  });
  assert.match(view.text, /Example host.*Coordinator.*Mini.*Offline.*Unknown.*Laptop.*Online.*0 B/);
  assert.match(view.text, /Local health.*Unavailable.*2 KiB/);
});

test("previews use labelled choices, trusted text and a sortable exact-value chart table", () => {
  const { C } = fixture("/previews", "?session=session-a&preview=decision");
  const view = C.previews.render({ previews: [
    { id: "decision", session: "session-a", status: "pending", title: "Layout", options: ["A", "B"], body: "<em>Literal</em>" },
    { id: "trend", session: "session-a", status: "reference", chart: {
      title: "Minutes", type: "line", labels: ["Earlier", "Now"], series: [{ name: "Minutes", values: [0, 42] }],
    } },
    { id: "hidden", session: "session-b", status: "pending", title: "Other session" },
  ] });
  assert.match(view.text, /Layout.*<em>Literal<\/em>.*Choose a response.*Send response.*Preview history.*Show exact values/);
  assert.doesNotMatch(view.text, /Other session/);
  assert.equal(view.find((node) => node.tag === "details").open, true);
  assert.equal(view.find((node) => node.tag === "em"), undefined);
  assert.equal(view.walk().filter((node) => node.attrs.type === "radio").length, 2);
  const sort = view.find((node) => node.tag === "button" && node.attrs.text === "Minutes");
  sort.events.click();
  assert.ok(view.find((node) => node.attrs["aria-sort"] === "ascending"));
});

test("settings submit the original revision and all edited fields together", async () => {
  const { window, C } = fixture("/settings");
  const posts = [];
  window.PL.post = async (url, body) => {
    posts.push([url, body]);
    return { ok: true, text: "{}" };
  };
  window.PL.confirm = async () => false;
  const result = C.settings.render({
    revision: "rev",
    sections: [
      { title: "Loops", fields: [{ id: "builder", value: "original", label: "Builder", editable: true }] },
      { title: "Show", fields: [{ id: "surface", value: "auto", label: "Surface", editable: true }] },
    ],
  });
  const edits = result.walk().filter((node) => node.tag === "input");
  edits[0].value = "new";
  edits[0].events.input();
  edits[1].value = "web";
  edits[1].events.input();
  await result.find((node) => node.tag === "form").events.submit({ preventDefault() {} });
  assert.equal(posts.length, 1);
  assert.equal(posts[0][0], "/api/settings/update");
  assert.equal(JSON.stringify(posts[0][1]), '{"revision":"rev","changes":{"builder":"new","surface":"web"},"preview":true}');
});

test("jobs preserve delivery status separately from a successful execution", () => {
  const { C } = fixture("/jobs", "?job=morning");
  const view = C.jobs.render({ jobs: [{
    id: "morning", name: "Morning report", status: "Succeeded", delivery: "failed", approval: "Approved",
    worker: "Example host", runs: [{ id: "run-1", status: "Succeeded", delivery: "failed" }],
  }] });
  assert.equal(view.find((node) => node.tag === "details").open, true);
  assert.match(view.text, /Morning report.*Succeeded.*Example host.*Approval.*Approved.*Delivery.*Failed.*run-1.*Succeeded.*Delivery.*Failed/);
});

test("mockup actions simulate feedback locally without running supplied markup", () => {
  const { C } = fixture("/previews");
  const view = C.previews.render({previews:[{id:"demo",status:"reference",title:"Review",variants:[
    {label:"Compact",body:"Example",blocks:[{kind:"button",label:"Run example",value:"<b>Local result</b>"}]}
  ]}]});
  view.find(n => n.tag==="button" && n.text.includes("Run example")).events.click();
  assert.match(view.text, /<b>Local result<\/b>/);
  assert.equal(view.find(n => n.tag==="b"), undefined);
});

test("cluster summary shows remote stages and distinguishes partial cost from unreported", () => {
  const { C } = fixture("/overview");
  const dashboard = { host:"example", active:true, at:"2026-12-13T12:00:00Z",
    machines:[{name:"Worker", online:true, state:"ready", active:1, codex:"Signed in", claude:"Check login"}],
    loops:[{branch:"fix/one",state:"assigned",phase:"building",cost:0.23,partial:true},{branch:"fix/two",state:"succeeded"}],
    job:{name:"Daily",enabled:true,state:"succeeded",delivery:"delivered",estimate:0.041} };
  const text = C.overview.render({dashboard}).text;
  assert.match(text,/Worker.*Signed in.*Check login.*Building.*0.23 +partial.*Unreported.*Daily.*Delivered.*0.041/);
  assert.doesNotMatch(C.jobs.render({dashboard}).text,/fix\/one/);
  dashboard.stale = true;
  const stale = C.overview.render({dashboard}).text;
  assert.match(stale,/Cluster data unavailable/);
  assert.doesNotMatch(stale,/Signed in|Building/);
});

test("inbox keeps the selected decision after a reorder and drops stale health alerts", () => {
  const { C } = fixture("/overview");
  const dashboard = {active:true, machines:[{name:"Example",online:true,health:{browser:"unavailable"}}]};
  const attention = [{id:"one",title:"First",reason:"One reason"}, {id:"two",title:"Second",reason:"Another reason"}];
  const view = C.overview.render({attention,dashboard});
  assert.match(view.text,/Browser unavailable/);
  const choices = view.walk().filter(n => n.attrs["aria-pressed"] !== undefined);
  choices[1].events.click();
  assert.match(view.text,/Another reason/);
  const updated = C.overview.render({attention:attention.reverse(),dashboard:{...dashboard,stale:true}});
  assert.match(updated.text,/Another reason/);
  assert.doesNotMatch(updated.text,/Browser unavailable|One reason/);
});

const sessionsFixture = { summary: "2 processes and 1 container for 1 session · 200 MB", left: 2, sessions: [{
  id: "s1", name: "docs", engine: "claude", repo: "docs", tab: "docs", state: "working", glyph: "/", stop: 2, matched: 1, entries: [
    { pid: 4101, start: "2026-12-13T11:00:00Z", command: "node server.js", ports: [3000], mem_mb: 120, match: "started here" },
    { pid: 4102, start: "2026-12-13T11:10:00Z", command: "npm run dev", dir: "/work/docs", ports: [5173], mem_mb: 80, match: "matched by folder" },
    { container: "cafe1234cafe1234", name: "db", image: "postgres:16", ports: [5432], match: "started here" },
  ] }] };

function sessionsPL(window) {
  window.PL.status = (text, kind) => window.PL.el("span", { text, class: "status " + kind });
  window.PL.empty = (title, body) => window.PL.el("div", { text: title }, body);
}

test("the sessions table renders and a row expands to its processes and containers", () => {
  const { window, C } = fixture("/sessions");
  sessionsPL(window);
  const view = C.sessions.render(sessionsFixture);
  assert.match(view.text, /2 processes and 1 container for 1 session · 200 MB/);
  assert.match(view.text, /‼ 2 left running from closed sessions · Review/);
  assert.match(view.text, /docs.*claude · docs · docs.*\/ working.*2 processes · 1 container · :3000 :5173 :5432.*200 MB/);
  const detail = view.find((node) => node.tag === "tr" && node.attrs.class === "detail");
  assert.ok(detail.attrs.hidden, "collapsed at first");
  view.find((node) => node.tag === "button" && node.attrs.text === "Show").events.click();
  assert.equal(detail.hidden, false);
  assert.match(detail.text, /4101.*node server.js.*:3000.*120 MB.*Stop/);
  assert.match(detail.text, /⧉.*db postgres:16.*:5432/);
  assert.match(detail.text, /\/work\/docs · matched by folder/);
  assert.match(detail.text, /Stop all 2 \(1 matched by folder or compose not included\).*Closing this session stops all 2\./);
});

test("a stop confirms in the page and posts the identities the page was shown", async () => {
  const { window, C } = fixture("/sessions");
  sessionsPL(window);
  const posts = [];
  const toasts = [];
  let asked;
  window.PL.confirm = async (opts) => { asked = opts; return true; };
  window.PL.toast = (text) => toasts.push(text);
  window.PL.get = async () => sessionsFixture;
  window.PL.post = async (url, body) => {
    posts.push([url, body]);
    return { ok: true, text: JSON.stringify({ lines: ["✓ stopped 4101 node server.js (SIGTERM)", "✓ stopped ⧉ cafe1234cafe db (docker stop)"], freed: "Freed 120 MB and ports :3000 :5432 + 1 container", refused: 0 }) };
  };
  const view = C.sessions.render(sessionsFixture);
  await view.find((node) => node.tag === "button" && /^Stop all 2/.test(node.attrs.text)).events.click();
  assert.match(asked.title, /Stop 2 items/);
  assert.match(asked.body, /4101 node · ⧉ db/);
  assert.equal(JSON.stringify(posts[0]), '["/api/processes/stop",{"items":[{"pid":4101,"start":"2026-12-13T11:00:00Z"},{"container":"cafe1234cafe1234"}]}]');
  assert.equal(toasts[0], "Stopped 2. Freed 120 MB and ports :3000 :5432 + 1 container");
});

test("left running ticks all but folder and compose matches, and the button counts them", () => {
  const { window, C } = fixture("/sessions/left");
  sessionsPL(window);
  const before = Array.from({ length: 12 }, (_, i) => ({ pid: 9000 + i, start: "2026-12-01T00:00:00Z", command: "next dev", mem_mb: 50 }));
  const view = C.left.render({ sessions: [{ id: "s9", name: "old docs", closed: "2026-12-13T09:00:00Z", entries: [
    { pid: 4901, start: "2026-12-12T00:00:00Z", command: "redis-server", mem_mb: 8, detached: true, match: "started here" },
    { pid: 4902, start: "2026-12-12T00:00:00Z", command: "vite", mem_mb: 40, match: "matched by folder" },
    { container: "beef5678", name: "cache", image: "redis:7", match: "started here" },
    { container: "cafe1234", name: "db", image: "postgres:16", match: "matched by compose" },
  ] }], before });
  const boxes = view.walk().filter((node) => node.attrs.type === "checkbox");
  assert.deepEqual(boxes.slice(0, 4).map((box) => box.checked), [true, false, true, false]);
  assert.equal(boxes.length, 4 + 10, "the first 10 started before tracking");
  assert.ok(boxes.slice(4).every((box) => !box.checked), "started before tracking is unticked");
  assert.match(view.text, /old docs · closed 4m ago/);
  assert.match(view.text, /Nothing here stops unless you tick it.*Show all 12/);
  const button = view.find((node) => node.tag === "button" && /selected/.test(node.attrs.text || node.text));
  assert.equal(button.attrs.text, "Stop 2 selected · frees 8 MB + 1 container");
  boxes[1].checked = true;
  boxes[1].events.change();
  boxes[4].checked = true;
  boxes[4].events.change();
  assert.equal(button.attrs.text, "Stop 4 selected · frees 98 MB + 1 container");
  assert.equal(view.attrs["data-draft"], "true");
});
