// Tests of order.js, run with `node --test localpage/_order.test.js`. The name starts with an
// underscore so that the binary's embed of this folder leaves it out.
"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const { dropMove, positionMove, applyMove } = require("./order.js");

const list = ["a", "b", "c", "d"];

test("drag before", () => {
  const request = dropMove(list, "d", "b", "before");
  assert.deepEqual(request, { id: "d", target: "b", place: "before" });
  assert.deepEqual(applyMove(list, request), ["a", "d", "b", "c"]);
  assert.equal(dropMove(list, "a", "b", "before"), null); // already there
  assert.equal(dropMove(list, "a", "a", "before"), null);
});

test("drag after", () => {
  const request = dropMove(list, "a", "c", "after");
  assert.deepEqual(request, { id: "a", target: "c", place: "after" });
  assert.deepEqual(applyMove(list, request), ["b", "c", "a", "d"]);
  assert.equal(dropMove(list, "b", "a", "after"), null); // already there
  assert.equal(dropMove(list, "a", "x", "after"), null); // not in this list
});

test("position first", () => {
  const request = positionMove(list, "c", 1);
  assert.deepEqual(request, { id: "c", target: "a", place: "before" });
  assert.deepEqual(applyMove(list, request), ["c", "a", "b", "d"]);
  assert.equal(positionMove(list, "a", 1), null);
});

test("position last", () => {
  const request = positionMove(list, "b", 4);
  assert.deepEqual(request, { id: "b", target: "d", place: "after" });
  assert.deepEqual(applyMove(list, request), ["a", "c", "d", "b"]);
  assert.deepEqual(positionMove(list, "b", 99), request); // past the end is the end
  assert.equal(positionMove(list, "d", 4), null);
});

test("position middle", () => {
  const request = positionMove(list, "a", 3);
  assert.deepEqual(request, { id: "a", target: "c", place: "after" });
  assert.deepEqual(applyMove(list, request), ["b", "c", "a", "d"]);
  assert.deepEqual(applyMove(list, positionMove(list, "d", 2)), ["a", "d", "b", "c"]);
  assert.equal(positionMove(list, "b", 2), null);
});
