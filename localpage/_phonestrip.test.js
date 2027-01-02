// Tests of phonestrip.js, run with `node --test localpage/_phonestrip.test.js` (TestLocalPageScripts
// runs it). The name starts with an underscore so the binary's embed leaves it out.
"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const phone = require("./phonestrip.js");

// A node as PL.el builds it, with only what the strip uses.
class Node {
  constructor(tag, attrs, children) {
    this.tag = tag;
    this.attrs = attrs || {};
    this.children = children.filter((c) => c !== null && c !== undefined);
    this.events = {};
  }
  addEventListener(event, run) { this.events[event] = run; }
  get text() { return [this.attrs.text || "", ...this.children.map((c) => typeof c === "string" ? c : c.text)].join(""); }
  find(tag) { return this.tag === tag ? this : this.children.map((c) => typeof c === "object" && c.find(tag)).find(Boolean); }
}
const el = (tag, attrs, ...children) => new Node(tag, attrs, children);

test("the strip in both states", () => {
  const presses = [];
  const press = (name, on) => presses.push([name, on]);
  const off = phone.strip(el, "loops", false, press);
  assert.equal(off.attrs["data-switch"], "loops");
  assert.equal(off.attrs.class, "banner plain");
  assert.equal(off.text, "☎ Phone access for loops — Off · your phone sees nothing hereTurn on for phone");
  off.find("button").events.click();
  const on = phone.strip(el, "loops", true, press);
  assert.equal(on.text, "☎ Phone access for loops — On · your phone sees the boardTurn off");
  on.find("button").events.click();
  assert.deepEqual(presses, [["loops", true], ["loops", false]]);
});

test("each switch says what the phone sees", () => {
  assert.equal(phone.view("jobs", true).state, "On · your phone sees the jobs");
  assert.equal(phone.view("chat", true).state, "On · your phone sees the chat room");
  assert.equal(phone.view("chat", false).button, "Turn on for phone");
});

test("the Loops page carries the chat switch under loops; Jobs its own", () => {
  assert.deepEqual(phone.pages["/board"], ["loops", "chat"]);
  assert.deepEqual(phone.pages["/jobs"], ["jobs"]);
  assert.equal(phone.pages["/overview"], undefined);
});
