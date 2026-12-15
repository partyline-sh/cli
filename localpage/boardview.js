// What the Loops board page draws, worked out from /api/board's columns with nothing of the page
// in it: the stage counts, the Active table's groups, the backlog's lists, the Done summary and
// the line under the title. board.js draws it; _boardview.test.js runs it under Node.
(function (root) {
  "use strict";

  const NEEDS = "Needs you", BACKLOG = "Backlog", DONE = "Done";
  // The Active table, top to bottom: what needs you, then what is nearest to finishing.
  const activeOrder = [NEEDS, "In review", "In progress", "Planned"];

  function byName(columns) {
    const out = {};
    for (const c of columns || []) out[c.name] = c.cards || [];
    return out;
  }

  // stages is the row of counts: every column in the board's order, except "Needs you" when
  // nothing needs you. Needs you is drawn in the accent; a stage with nothing is drawn dim.
  function stages(columns, doneDays) {
    return (columns || []).filter((c) => c.name !== NEEDS || c.cards.length).map((c) => ({
      name: c.name,
      count: c.cards.length,
      accent: c.name === NEEDS,
      zero: c.cards.length === 0,
      unit: c.name === DONE && doneDays ? doneDays + (doneDays === 1 ? " day" : " days") : "",
      active: activeOrder.includes(c.name),
    }));
  }

  // keepStage is the Active table's stage filter after a refresh: "" when that stage has no tile
  // to press (nothing needs you any more) or is not a stage of the table.
  function keepStage(columns, stage) {
    return stage && stages(columns).some((s) => s.active && s.name === stage) ? stage : "";
  }

  // repos is every repository on the board, by name.
  function repos(columns) {
    const seen = new Set();
    for (const c of columns || []) for (const card of c.cards) if (card.project || card.repo) seen.add(card.project || card.repo);
    return [...seen].sort((a, b) => a.localeCompare(b));
  }

  // active is the Active table's groups. by is "stage" or "repo"; repo keeps one repository
  // ("" for all); stage keeps one stage ("" for all). Each card keeps its stage in .stage.
  function active(columns, opts) {
    opts = opts || {};
    const cols = byName(columns);
    const rows = [];
    for (const name of activeOrder) {
      if (opts.stage && opts.stage !== name) continue;
      for (const card of cols[name] || []) {
        if (opts.repo && (card.project || card.repo) !== opts.repo) continue;
        rows.push(Object.assign({ stage: name }, card));
      }
    }
    if (opts.by === "repo") {
      const groups = new Map();
      for (const r of rows) {
        const key = r.project || r.repo || "";
        if (!groups.has(key)) groups.set(key, []);
        groups.get(key).push(r);
      }
      return [...groups.keys()].sort((a, b) => a.localeCompare(b)).map((k) => ({ title: k, repo: true, accent: false, cards: groups.get(k) }));
    }
    return activeOrder.map((name) => ({ title: name, repo: false, accent: name === NEEDS, cards: rows.filter((r) => r.stage === name) }))
      .filter((g) => g.cards.length);
  }

  // backlog is the Backlog column as one list per repository, each in its own order, with each
  // card's one-based position in its list.
  function backlog(columns) {
    const lists = new Map();
    for (const card of byName(columns)[BACKLOG] || []) {
      const key = card.list || card.project || card.repo || "";
      if (!lists.has(key)) lists.set(key, { list: key, repo: card.project || card.repo || "", cards: [] });
      lists.get(key).cards.push(card);
    }
    return [...lists.values()].map((l) => {
      const ids = l.cards.filter((c) => c.backlog).map((c) => c.backlog);
      return Object.assign(l, { ids: ids, cards: l.cards.map((c) => Object.assign({ position: c.backlog ? ids.indexOf(c.backlog) + 1 : 0 }, c)) });
    });
  }

  // done is the Done panel: how the finished cards ended, and the first few of them.
  function done(columns, shown) {
    const cards = byName(columns)[DONE] || [];
    const mix = { ok: 0, failed: 0, stopped: 0 };
    for (const c of cards) {
      if (c.outcome === "failed") mix.failed++;
      else if (c.outcome === "stopped") mix.stopped++;
      else mix.ok++;
    }
    const n = shown === undefined ? 3 : shown;
    return { mix: mix, total: cards.length, first: cards.slice(0, n), rest: cards.slice(n) };
  }

  // meta is the line under the title: "15 loops · 3 repositories · nothing needs you".
  function meta(columns) {
    let loops = 0;
    for (const c of columns || []) loops += c.cards.length;
    const r = repos(columns).length;
    const needs = (byName(columns)[NEEDS] || []).length;
    return [loops + (loops === 1 ? " loop" : " loops"), r + (r === 1 ? " repository" : " repositories"),
      needs ? needs + (needs === 1 ? " needs you" : " need you") : "nothing needs you"].join(" · ");
  }

  const api = { stages: stages, keepStage: keepStage, repos: repos, active: active, backlog: backlog, done: done, meta: meta, activeOrder: activeOrder };
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.partylineBoardView = api;
})(typeof globalThis !== "undefined" ? globalThis : this);
