// Tests of boardview.js, run with `node --test localpage/_boardview.test.js` (TestLocalPageScripts
// runs it). The name starts with an underscore so the binary's embed leaves it out.
"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const view = require("./boardview.js");

const card = (title, project, more) => Object.assign({ title: title, repo: project, project: project }, more);
function board(needs) {
  return [
    { name: "Needs you", cards: needs ? [card("Approve batch", "docs-site", { kind: "accent" })] : [] },
    { name: "Backlog", cards: [card("Dark mode", "mobile-app", { backlog: "b1", list: "/w/mobile/.git", movable: true }), card("Cache avatars", "mobile-app", { backlog: "b2", list: "/w/mobile/.git", movable: true }), card("Search box", "docs-site", { backlog: "b3", list: "/w/docs/.git", movable: true })] },
    { name: "Planned", cards: [] },
    { name: "In progress", cards: [card("Paginate", "billing-api"), card("Offline queue", "mobile-app")] },
    { name: "In review", cards: [card("Rate-limit", "billing-api")] },
    { name: "Done", cards: [card("a", "billing-api", { outcome: "merged" }), card("b", "mobile-app", { outcome: "ready" }), card("c", "docs-site", { outcome: "failed" }), card("d", "docs-site", { outcome: "stopped" }), card("e", "docs-site", { outcome: "merged" })] },
  ];
}

test("stage counts", () => {
  const quiet = view.stages(board(false), 3);
  assert.deepEqual(quiet.map((s) => s.name), ["Backlog", "Planned", "In progress", "In review", "Done"]);
  assert.deepEqual(quiet.map((s) => s.count), [3, 0, 2, 1, 5]);
  assert.equal(quiet[1].zero, true);
  assert.equal(quiet[4].unit, "3 days");
  const busy = view.stages(board(true), 1);
  assert.equal(busy[0].name, "Needs you");
  assert.equal(busy[0].accent, true);
  assert.equal(busy[5].unit, "1 day");
  assert.deepEqual(busy.filter((s) => s.active).map((s) => s.name), ["Needs you", "Planned", "In progress", "In review"]);
});

test("active by stage, needs you first", () => {
  const g = view.active(board(true), {});
  assert.deepEqual(g.map((x) => [x.title, x.cards.length]), [["Needs you", 1], ["In review", 1], ["In progress", 2]]);
  assert.equal(g[0].accent, true);
  assert.equal(g[2].cards[0].stage, "In progress");
});

test("active filtered and by repository", () => {
  assert.deepEqual(view.active(board(true), { repo: "billing-api" }).map((x) => [x.title, x.cards.length]), [["In review", 1], ["In progress", 1]]);
  assert.deepEqual(view.active(board(true), { stage: "In progress" }).map((x) => x.title), ["In progress"]);
  const byRepo = view.active(board(true), { by: "repo" });
  assert.deepEqual(byRepo.map((x) => [x.title, x.cards.length]), [["billing-api", 2], ["docs-site", 1], ["mobile-app", 1]]);
  assert.equal(byRepo[0].repo, true);
  assert.deepEqual(view.active(board(false), { stage: "Needs you" }), []);
});

test("backlog lists and positions", () => {
  const lists = view.backlog(board(false));
  assert.deepEqual(lists.map((l) => [l.repo, l.ids.join(" ")]), [["mobile-app", "b1 b2"], ["docs-site", "b3"]]);
  assert.deepEqual(lists[0].cards.map((c) => c.position), [1, 2]);
});

test("done summary", () => {
  const d = view.done(board(false));
  assert.deepEqual(d.mix, { ok: 3, failed: 1, stopped: 1 });
  assert.equal(d.first.length, 3);
  assert.equal(d.rest.length, 2);
  assert.equal(view.done([]).total, 0);
});

test("a stage filter without its tile is dropped", () => {
  assert.equal(view.keepStage(board(true), "Needs you"), "Needs you");
  assert.equal(view.keepStage(board(false), "Needs you"), ""); // nothing needs you: no tile to press again
  assert.equal(view.keepStage(board(false), "Planned"), "Planned"); // a zero tile is still there
  assert.equal(view.keepStage(board(false), "Backlog"), ""); // not a filter of the table
  assert.equal(view.keepStage(board(false), ""), "");
});

test("meta line", () => {
  assert.equal(view.meta(board(false)), "11 loops · 3 repositories · nothing needs you");
  assert.equal(view.meta(board(true)), "12 loops · 3 repositories · 1 needs you");
  assert.deepEqual(view.repos(board(false)), ["billing-api", "docs-site", "mobile-app"]);
});
