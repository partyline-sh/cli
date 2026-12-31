// Tests of ui.js and gallery.js's parts without a page, run with `node --test localpage/_ui.test.js`
// (TestLocalPageScripts runs it). The name starts with an underscore so the binary's embed leaves it out.
"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const ui = require("./ui.js");
const gallery = require("./gallery.js");

test("ago", () => {
  assert.equal(ui.ago(4000), "4s");
  assert.equal(ui.ago(3 * 60000 + 5000), "3m");
  assert.equal(ui.ago(5 * 3600000), "5h");
  assert.equal(ui.ago(3 * 86400000), "3d");
  assert.equal(ui.ago(-10), "0s");
});

test("one swatch per name, from the six", () => {
  assert.equal(ui.swatch("billing-api"), ui.swatch("billing-api"));
  for (const name of ["a", "docs-site", "mobile-app", "ünïcode"]) assert.match(ui.swatch(name), /^c[0-5]$/);
  ui.swatches(["billing-api", "docs-site", "mobile-app"]);
  assert.deepEqual(["billing-api", "docs-site", "mobile-app"].map(ui.swatch), ["c0", "c1", "c2"]);
  ui.swatches([]);
});

test("the nav names each page once", () => {
  const paths = ui.pages.map((p) => p.path);
  assert.deepEqual(paths, ["/overview", "/sessions", "/sessions/left", "/board", "/jobs", "/machines", "/", "/previews", "/settings", "/boundaries"]);
  assert.equal(new Set(paths).size, paths.length);
});

test("gallery hash", () => {
  assert.deepEqual(gallery.parseHash("#item=3", 9), { index: 2, view: "single", other: 3 });
  assert.deepEqual(gallery.parseHash("#item=9&view=compare&with=2", 9), { index: 8, view: "compare", other: 1 });
  assert.deepEqual(gallery.parseHash("#item=99&view=grid", 9), { index: 8, view: "grid", other: 7 });
  assert.deepEqual(gallery.parseHash("", 9), { index: 0, view: "single", other: 1 });
  assert.deepEqual(gallery.parseHash("#item=x&view=nope", 3), { index: 0, view: "single", other: 1 });
  assert.deepEqual(gallery.parseHash("#item=2&view=compare&with=2", 3), { index: 1, view: "compare", other: 0 });
  assert.deepEqual(gallery.parseHash("#item=1", 1), { index: 0, view: "single", other: 0 });
  for (const s of [{ index: 2, view: "single", other: 3 }, { index: 4, view: "compare", other: 0 }, { index: 0, view: "grid", other: 1 }]) {
    const back = gallery.parseHash(gallery.formatHash(s), 9);
    assert.equal(back.index, s.index);
    assert.equal(back.view, s.view);
    if (s.view === "compare") assert.equal(back.other, s.other);
  }
});

test("gallery clamp", () => {
  assert.equal(gallery.clamp(-1, 5), 0);
  assert.equal(gallery.clamp(7, 5), 4);
  assert.equal(gallery.clamp(2, 0), 0);
});
