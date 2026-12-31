// Tests of approval.js, run by _tests.cjs (TestLocalPageScripts runs them too).
"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const approval = require("./approval.js");

class Node {
  constructor(tag, attrs, children) {
    this.tag = tag;
    this.attrs = attrs || {};
    this.disabled = !!this.attrs.disabled;
    this.items = children.filter((c) => c !== null && c !== undefined);
    this.events = {};
  }
  addEventListener(event, run) { this.events[event] = run; }
  walk() { return [this, ...this.items.flatMap((c) => c instanceof Node ? c.walk() : [])]; }
  get text() { return [this.attrs.text, ...this.items.map((c) => c instanceof Node ? c.text : c)].filter((t) => t !== undefined && t !== "").join(" "); }
}
const el = (tag, attrs, ...children) => new Node(tag, attrs, children);

// The server's answer for a disputed finding, as /api/loops/waiting gives it.
const item = {
  run: "d1d1d1", kind: "dispute", status: "needs you", position: "1 of 2 waiting", finding: "F2-1", revision: 1,
  where: "billing-api · loop d1d1d1 · round 2 of 6",
  heading: "A reviewer and the builder disagree. You decide.",
  sections: [
    { title: "What happened", lines: [{ text: "Codex found: <img src=x onerror=alert(1)> the error is dropped." }] },
    { title: "What runs", lines: [{ label: "checks", text: "$ go test ./...", code: true }] },
  ],
  choices: [
    { key: "d", action: "dismiss", label: "Accept the risk and carry on", line: "It is not raised again (4 rounds left).", suggested: "the builder suggests this" },
    { key: "f", action: "fix", label: "Make the builder fix it", line: "One more round to fix it (4 rounds left)." },
    { key: "r", action: "reject", label: "Reject with a note", line: "You say what should change." },
  ],
  footer: [{ key: "v", label: "the finding and code" }, { key: "s", action: "stop", label: "stop" }],
};
const note = "Sign in with ctrl-\\ W to decide here";

test("the card shows the popup's sections and a button per choice", () => {
  const picked = [];
  const card = approval.card(item, { decide: true, actions: approval.WEB, pick: (i, c) => picked.push(c.action) }, el);
  const text = card.text;
  for (const want of ["● needs you · 1 of 2 waiting", "billing-api · loop d1d1d1", "You decide.", "What happened", "What runs", "$ go test ./...", "What to do", "the builder suggests this", "(4 rounds left)"]) {
    assert.ok(text.includes(want), want + " missing from: " + text);
  }
  assert.ok(card.walk().some((n) => n.tag === "code" && n.attrs.text === "$ go test ./..."));
  const buttons = card.walk().filter((n) => n.tag === "button");
  assert.deepEqual(buttons.map((b) => b.attrs.text), ["Accept the risk and carry on", "Make the builder fix it", "Reject with a note", "Stop"]);
  assert.deepEqual(buttons.map((b) => b.disabled), [false, false, true, false]);
  assert.ok(text.includes("Reject with a note in the popup"));
  assert.ok(card.walk().find((n) => n.tag === "li" && n.attrs.class.includes("suggested")).text.includes("Accept the risk"));
  buttons[1].events.click();
  assert.deepEqual(picked, ["fix"]);
});

test("a view-only sign-in gets every button disabled, with how to sign in to decide", () => {
  const card = approval.card(item, { decide: false, note: note, pick: () => assert.fail("picked") }, el);
  const buttons = card.walk().filter((n) => n.tag === "button");
  assert.ok(buttons.length === 4 && buttons.every((b) => b.disabled && !b.events.click));
  assert.ok(card.text.includes(note));
});

test("every value goes on the page as text: no markup is built from the server's words", () => {
  const card = approval.card(item, { decide: true, pick: () => {} }, el);
  for (const n of card.walk()) {
    assert.ok(!("html" in n.attrs) && !("innerHTML" in n.attrs) && !("style" in n.attrs), JSON.stringify(n.attrs));
  }
  assert.ok(card.walk().some((n) => n.attrs.text === "Codex found: <img src=x onerror=alert(1)> the error is dropped."));
});

test("deciding asks for a code, then sends it back for that one choice", async () => {
  const sent = [];
  const notices = [];
  const pl = {
    post: async (url, body) => {
      sent.push([url, body]);
      return url === "/api/loops/code" ? { ok: true, text: JSON.stringify({ code: "4821", seconds: 120, label: "fix F2-1 on loop d1d1d1" }) }
        : { ok: true, text: JSON.stringify({ done: "fix loop d1d1d1" }) };
    },
    codeConfirm: async (opts) => { assert.equal(opts.code, "4821"); assert.ok(opts.body.includes("2 minutes")); return "4821"; },
    notice: (text, kind) => notices.push([text, kind]),
  };
  await approval.decide(item, item.choices[1], pl);
  assert.deepEqual(sent, [
    ["/api/loops/code", { loop: "d1d1d1", choice: "fix", finding: "F2-1", revision: 1 }],
    ["/api/loops/decide", { loop: "d1d1d1", choice: "fix", finding: "F2-1", code: "4821" }],
  ]);
  assert.deepEqual(notices, [["Fix loop d1d1d1.", "ok"]]);

  // Cancelled: nothing is sent back. Refused: the server's reason is said.
  sent.length = 0;
  notices.length = 0;
  await approval.decide(item, item.choices[0], Object.assign({}, pl, { codeConfirm: async () => "" }));
  assert.equal(sent.length, 1);
  assert.deepEqual(notices, [["Nothing was decided.", ""]]);
  notices.length = 0;
  await approval.decide(item, item.choices[0], Object.assign({}, pl, { post: async () => ({ ok: false, text: "Refused: " + note + "." }) }));
  assert.deepEqual(notices, [["Refused: " + note + ".", "fail"]]);
});
