// The Loops board on the local page. It talks only to the server that served it and puts every
// value on the page as text. What it draws is worked out in boardview.js; the one thing it
// changes is the order of backlog items, through order.js: a drop and the position control both
// end in the same request.
"use strict";

const order = window.partylineOrder;
const view = window.partylineBoardView;
const { el } = PL;
const fresh = PL.freshness();
let data = { columns: [], done_days: 0 };
// What waits for the person, from /api/loops/waiting: the popup's screens, by run.
let waiting = { decide: false, items: [] };
const approval = window.partylineApproval;
let by = "stage", repo = "", stage = "";
let dragged = null; // the backlog item being dragged: { id, list }
// A position picked and not yet moved: { select, go, from, at }. The timer does not redraw over
// it, and says so in the header; Escape, leaving the row, picking the old position again or a
// minute without a move puts it back.
let picking = null;
const pickFor = 60000;

function cancelPick() {
  if (!picking) return;
  picking.select.value = String(picking.from);
  picking.go.hidden = true;
  picking = null;
  fresh.pause("");
}

// pick makes a choice on a waiting loop (approval.js), then draws the board again.
async function pick(item, choice) {
  fresh.pause("Paused while you decide");
  try {
    await approval.decide(item, choice, PL);
  } catch (err) {
    PL.notice("Could not reach Partyline: " + err.message + ". Nothing was decided.", "fail");
  }
  fresh.pause("");
  await refresh(false, true);
}

// send asks the server for a move and draws the board again; a refusal is said with the server's reason.
async function send(request) {
  if (!request) return;
  picking = null;
  fresh.pause("");
  try {
    const res = await PL.post("/api/backlog/move", request);
    await refresh(false);
    if (!res.ok) PL.notice(res.text || "The item was not moved.", "fail");
  } catch (err) {
    PL.notice("Could not reach Partyline: " + err.message, "fail");
  }
}

function drawStages() {
  const list = view.stages(data.columns, data.done_days);
  const box = document.getElementById("counts");
  box.classList.add("board-stats");
  box.style.setProperty("--n", String(list.length));
  box.replaceChildren(...list.map((s) => {
    const b = el("button", { type: "button", class: "stat" + (s.accent ? " accent" : "") + (s.zero ? " zero" : ""),
      "aria-pressed": s.active ? String(stage === s.name) : null },
    el("div", { class: "stat-label", text: s.name }),
    el("div", { class: "stat-value" }, String(s.count), s.unit ? el("span", { class: "unit", text: s.unit }) : null));
    b.addEventListener("click", () => {
      if (s.active) {
        stage = stage === s.name ? "" : s.name;
        draw();
      } else {
        // Backlog and Done have panels of their own: go to it.
        const panel = document.getElementById(s.name === "Backlog" ? "backlog-panel" : "done-panel");
        panel.scrollIntoView({ block: "start", behavior: "smooth" });
        panel.focus({ preventScroll: true });
      }
    });
    return b;
  }));
}

function row(card, phoneRepo) {
  const sub = [card.detail, card.where].filter(Boolean).join(" · ");
  return el("tr", { class: card.stage === "Needs you" ? "needs" : null },
    el("td", {},
      el("div", { class: "t", title: card.title, text: card.title }),
      el("div", { class: "sub", title: sub }, phoneRepo ? el("span", { class: "phone-only", text: (card.project || card.repo) + (sub ? " · " : "") }) : null, sub),
      el("span", { class: "phone-only row-state" }, PL.status(card.status || card.stage, card.kind))),
    el("td", { class: "repo" }, PL.chip(card.repo || card.project || "")),
    el("td", { class: "state" }, PL.status(card.status || card.stage, card.kind)),
    el("td", { class: "n", text: card.age || "" }));
}

function drawActive() {
  const all = view.active(data.columns, {});
  const groups = view.active(data.columns, { by: by, repo: repo, stage: stage });
  const shown = groups.reduce((n, g) => n + g.cards.length, 0);
  let sub = all.reduce((n, g) => n + g.cards.length, 0) + " running or waiting";
  if (stage || repo) sub += " · showing " + shown + ": " + [stage, repo].filter(Boolean).join(", ");
  document.getElementById("active-sub").textContent = sub;
  PL.segmented(document.getElementById("group-by"), [{ value: "stage", label: "By stage" }, { value: "repo", label: "By repository" }], by, (v) => { by = v; draw(); });
  const repos = view.repos(data.columns);
  if (repo && !repos.includes(repo)) repo = "";
  const filter = document.getElementById("repo-filter");
  PL.segmented(filter, [{ value: "", label: "All repos" }, ...repos.map((r) => ({ value: r, label: r }))], repo, (v) => { repo = v; draw(); });
  filter.parentElement.hidden = repos.length < 2;
  const body = [];
  for (const g of groups) {
    body.push(el("tr", { class: "group" + (g.accent ? " accent" : "") + (g.repo ? " repo-group" : "") },
      el("th", { colspan: "4", scope: "rowgroup" }, g.repo ? PL.chip(g.title) : g.title, el("span", { class: "count", text: String(g.cards.length) }))));
    for (const c of g.cards) {
      body.push(row(c, !g.repo));
      const item = c.run && waiting.items.find((i) => i.run === c.run);
      if (item) body.push(el("tr", { class: "approval-row" }, el("td", { colspan: "4" }, approval.card(item, { decide: waiting.decide, note: waiting.note, actions: waiting.actions, pick: pick }, el))));
    }
  }
  document.getElementById("rows").replaceChildren(...body);
  const empty = document.getElementById("rows-empty");
  empty.hidden = body.length > 0;
  empty.replaceChildren(stage || repo ? PL.empty("Nothing here with this filter", "Press the count again, or pick All repos.")
    : PL.empty("Nothing running", "Loops that are building, in review or waiting for you show here."));
}

function backlogRow(card, list) {
  const node = el("li", { class: "bl" + (card.movable ? " movable" : "") });
  const pos = el("span", { class: "pos" });
  const end = el("div", { class: "end" }, PL.status(card.status || "waiting", card.kind));
  if (card.movable && list.ids.length > 1) {
    const select = el("select", { "aria-label": "Position of " + card.title + ", of " + list.ids.length });
    list.ids.forEach((_, i) => select.append(el("option", { value: String(i + 1), text: String(i + 1) })));
    select.value = String(card.position);
    const go = el("button", { type: "button", class: "button small", text: "Move", hidden: true });
    let pressing = false; // the pointer is down on Move: leaving the select for it is not leaving the row
    select.addEventListener("change", () => {
      if (Number(select.value) === card.position) return cancelPick();
      if (picking && picking.select !== select) cancelPick();
      picking = { select: select, go: go, from: card.position, at: Date.now() };
      go.hidden = false;
      fresh.pause("Paused while you move an item: press Move, or Escape");
    });
    for (const n of [select, go]) {
      n.addEventListener("keydown", (e) => {
        if (e.key === "Escape" && picking && picking.select === select) { e.preventDefault(); cancelPick(); select.focus(); }
      });
    }
    go.addEventListener("pointerdown", () => { pressing = true; });
    node.addEventListener("focusout", () => setTimeout(() => {
      if (!pressing && picking && picking.select === select && !node.contains(document.activeElement)) cancelPick();
    }, 0));
    go.addEventListener("click", () => { pressing = false; send(order.positionMove(list.ids, card.backlog, Number(select.value))); });
    pos.append(select);
    end.append(go);
  } else {
    pos.textContent = card.position ? String(card.position) : "";
  }
  const sub = [card.detail, card.why, card.note, card.age ? "added " + card.age + " ago" : ""].filter(Boolean).join(" · ");
  node.append(el("span", { class: "grip", "aria-hidden": "true", text: card.movable ? "⋮⋮" : "" }), pos,
    el("div", { class: "body" }, el("div", { text: card.title }), sub ? el("div", { class: "sub", text: sub }) : null), end);
  if (!card.movable) return node;
  node.setAttribute("draggable", "true");
  node.addEventListener("dragstart", (e) => {
    dragged = { id: card.backlog, list: list.list };
    node.classList.add("dragging");
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", card.backlog);
  });
  node.addEventListener("dragend", () => { dragged = null; node.classList.remove("dragging"); });
  const place = (e) => (e.clientY - node.getBoundingClientRect().top < node.getBoundingClientRect().height / 2 ? "before" : "after");
  const mark = (p) => { node.classList.toggle("drop-before", p === "before"); node.classList.toggle("drop-after", p === "after"); };
  node.addEventListener("dragover", (e) => {
    if (dragged && dragged.list === list.list && dragged.id !== card.backlog) { e.preventDefault(); mark(place(e)); }
  });
  node.addEventListener("dragleave", () => mark(""));
  node.addEventListener("drop", (e) => {
    e.preventDefault();
    mark("");
    if (dragged) send(order.dropMove(list.ids, dragged.id, card.backlog, place(e)));
  });
  return node;
}

function drawBacklog() {
  cancelPick(); // its select is about to be replaced
  const lists = view.backlog(data.columns);
  const total = lists.reduce((n, l) => n + l.cards.length, 0);
  document.getElementById("backlog-count").textContent = String(total);
  const box = document.getElementById("backlog");
  if (!total) {
    box.replaceChildren(PL.empty("Nothing waiting", "Add to the backlog from the terminal board."));
    return;
  }
  box.replaceChildren(...lists.flatMap((l) => [
    el("div", { class: "bl-repo" }, PL.chip(l.repo), el("span", { class: "dim", text: l.cards.length + (l.cards.length === 1 ? " item" : " items") })),
    el("ol", { class: "bl-list", "aria-label": "Backlog of " + l.repo }, ...l.cards.map((c) => backlogRow(c, l))),
  ]));
}

function doneRow(c) {
  return el("div", { class: "dn" }, el("span", { text: c.title }), el("span", { class: "age", text: c.age || "" }),
    el("div", { class: "meta" }, PL.chip(c.repo || c.project || ""), PL.status(c.status || "done", c.kind)));
}

function drawDone() {
  const d = view.done(data.columns);
  document.getElementById("done-count").textContent = String(d.total);
  document.getElementById("done-sub").textContent = data.done_days ? "Last " + data.done_days + (data.done_days === 1 ? " day" : " days") : "";
  const box = document.getElementById("done");
  if (!d.total) {
    box.replaceChildren(PL.empty("Nothing finished lately", "All finished loops: o on the terminal board."));
    return;
  }
  const part = (cls, n) => { const i = el("i", { class: cls }); i.style.flexGrow = String(n); return i; };
  const nodes = [el("div", { class: "done-sum" },
    el("div", { class: "mix", role: "img", "aria-label": d.mix.ok + " merged or ready, " + d.mix.failed + " failed, " + d.mix.stopped + " stopped" },
      part("ok", d.mix.ok), part("failed", d.mix.failed), part("stopped", d.mix.stopped)),
    el("div", { class: "legend" }, el("span", { text: d.mix.ok + " PR merged or ready" }), el("span", { text: d.mix.failed + " failed" }), el("span", { text: d.mix.stopped + " stopped" }))),
  ...d.first.map(doneRow)];
  if (d.rest.length) {
    const more = el("details", { class: "more" }, el("summary", { text: "Show " + d.rest.length + " more · older ones: o on the terminal board" }), ...d.rest.map(doneRow));
    const open = document.querySelector("#done details.more");
    if (open && open.open) more.open = true;
    nodes.push(more);
  } else {
    nodes.push(el("div", { class: "more-note", text: "Older ones: o on the terminal board." }));
  }
  box.replaceChildren(...nodes);
}

function draw() {
  const focused = focusKey(document.activeElement);
  drawAll();
  if (focused && focusKey(document.activeElement) !== focused) {
    const again = [...document.querySelectorAll("button, select, a, summary")].find((n) => focusKey(n) === focused);
    if (again) again.focus({ preventScroll: true });
  }
}

function drawAll() {
  stage = view.keepStage(data.columns, stage); // a stage whose tile has gone filters nothing
  PL.swatches(view.repos(data.columns));
  document.getElementById("meta").textContent = view.meta(data.columns);
  drawStages();
  drawActive();
  drawBacklog();
  drawDone();
}

// focusKey names the focused control well enough to find it again after a redraw.
function focusKey(n) {
  return n && n !== document.body ? n.tagName + "|" + (n.getAttribute("aria-label") || n.textContent) : "";
}

let last = "";
async function refresh(byTimer, keepNotice) {
  try {
    await PL.session(byTimer);
    const [next, wait] = await Promise.all([PL.get("/api/board", byTimer), PL.get("/api/loops/waiting", byTimer)]);
    fresh();
    if (byTimer !== true && !keepNotice) PL.notice("");
    const text = JSON.stringify([next, wait]);
    if (text === last) return; // nothing changed: leave the page, and its focus, as it is
    last = text;
    data = next;
    waiting = wait;
    draw();
  } catch (err) {
    PL.notice("Could not load the board: " + err.message + ". The page's server stops when it has not been used for a while: open the page from Partyline again.", "fail");
  }
}

PL.nav("/board");
document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(false); });
setInterval(() => {
  if (picking && Date.now() - picking.at > pickFor) cancelPick();
  if (dragged) fresh.pause("Paused while you drag");
  else if (!picking && !document.hidden) refresh(true);
}, 5000);
refresh(false);
