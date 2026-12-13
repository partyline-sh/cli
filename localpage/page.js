// The usage page. It talks only to the server that served it, draws its own charts as SVG, and
// puts every value on the page as text, never as markup.
"use strict";

const classes = [
  ["input", "Input, full rate"],
  ["cache_write", "Cache writes"],
  ["cache_read", "Cache reads"],
  ["output", "Output"],
];
const filterNames = ["account", "engine", "model", "project", "kind"];
const svgSpace = document.getElementById("svg-seed").namespaceURI;
const form = document.getElementById("filters");
const measure = document.getElementById("measure");
const { el, get, notice } = PL;
const fresh = PL.freshness();
let generation = 0;

function svg(tag, attrs, text) {
  const node = document.createElementNS(svgSpace, tag);
  for (const [k, v] of Object.entries(attrs || {})) node.setAttribute(k, v);
  if (text !== undefined) node.textContent = text;
  return node;
}

function count(n) {
  if (n >= 1e9) return (n / 1e9).toFixed(2) + "B";
  if (n >= 1e6) return (n / 1e6).toFixed(1) + "M";
  if (n >= 1e3) return (n / 1e3).toFixed(1) + "k";
  return String(n);
}

function exact(n) { return n.toLocaleString("en-US") + " tokens"; }

// A job run whose record holds no tokens is said to be not reported, never shown as none used.
function notReported(r) {
  const n = r.runs_tokens_not_reported || 0;
  return n ? n + (n === 1 ? " run" : " runs") + ": tokens not reported" : "";
}

function pageQuery() {
  const p = new URLSearchParams({ since: form.elements.since.value });
  for (const name of filterNames) {
    const v = form.elements[name].value;
    if (v) p.set(name, v);
  }
  return "/api/page?" + p.toString();
}

function fillOptions(select, values) {
  const chosen = select.value;
  const keep = [select.options[0]];
  const keys = values.slice();
  if (chosen && !keys.includes(chosen)) keys.unshift(chosen);
  select.replaceChildren(...keep, ...keys.map((k) => el("option", { value: k, text: k })));
  select.value = chosen;
}

function totals(rep) {
  const cards = classes.map(([key, name]) => {
    const now = rep.total[key], before = rep.previous[key];
    let change = "nothing in the period before", dir = "";
    if (before > 0) {
      const pct = Math.round(((now - before) / before) * 100);
      change = (pct > 0 ? "+" : "") + pct + "% against the period before (" + count(before) + ")";
      dir = pct > 0 ? " up" : pct < 0 ? " down" : "";
    }
    return el("div", { class: "stat " + key },
      el("div", { class: "stat-label", text: name }),
      el("div", { class: "stat-value", text: count(now), title: exact(now) }),
      el("div", { class: "stat-note" + dir, text: change }));
  });
  document.getElementById("totals").replaceChildren(...cards);
  document.getElementById("range").textContent = rep.since + " to " + rep.until + " · local days (UTC" + rep.utc_offset + ") · tokens read from the history on this machine";
}

function dayCharts(rep) {
  const days = rep.rows.slice().reverse(); // oldest first
  const w = 300, h = 120, left = 4, top = 14, bottom = 16, plot = h - top - bottom;
  const charts = classes.map(([key, name]) => {
    const max = Math.max(1, ...days.map((d) => d.tokens[key]));
    const step = (w - 2 * left) / Math.max(1, days.length);
    const root = svg("svg", { viewBox: "0 0 " + w + " " + h, role: "img", "aria-label": name + " per day; the table below has the figures" });
    root.append(svg("text", { x: left, y: 10 }, name + " · highest day " + count(max)));
    root.append(svg("line", { x1: left, x2: w - left, y1: h - bottom + 0.5, y2: h - bottom + 0.5 }));
    days.forEach((d, i) => {
      const bar = (d.tokens[key] / max) * plot;
      const rect = svg("rect", { class: key, x: left + i * step + step * 0.12, y: h - bottom - bar, width: Math.max(1, step * 0.76), height: bar });
      rect.append(svg("title", {}, d.key + ": " + exact(d.tokens[key])));
      root.append(rect);
    });
    if (days.length) {
      root.append(svg("text", { x: left, y: h - 4 }, days[0].key));
      root.append(svg("text", { x: w - left, y: h - 4, "text-anchor": "end" }, days[days.length - 1].key));
    }
    return el("div", { class: "chart" }, root);
  });
  document.getElementById("days").replaceChildren(...charts);

  const head = el("tr", {}, el("th", { text: "Day" }), ...classes.map(([, name]) => el("th", { class: "n", text: name })));
  const body = rep.rows.map((d) => el("tr", {}, el("td", { text: d.key }),
    ...classes.map(([key]) => el("td", { class: "n", text: count(d.tokens[key]), title: exact(d.tokens[key]) }))));
  document.getElementById("days-table").replaceChildren(el("thead", {}, head), el("tbody", {}, ...body));
}

function share(id, rep) {
  const key = measure.value;
  const rows = rep.rows.filter((r) => r.tokens[key] > 0).sort((a, b) => b.tokens[key] - a.tokens[key]);
  const sum = rows.reduce((n, r) => n + r.tokens[key], 0);
  const head = el("tr", {}, el("th", { text: "Name" }), el("th", { class: "n", text: "Tokens" }), el("th", { class: "n", text: "Share" }), el("th", { text: "" }));
  const body = rows.slice(0, 12).map((r) => {
    const part = r.tokens[key] / sum;
    const bar = svg("svg", { viewBox: "0 0 100 10", preserveAspectRatio: "none", "aria-hidden": "true" });
    bar.append(svg("rect", { class: "track", x: 0, y: 3, width: 100, height: 4 }), svg("rect", { class: key, x: 0, y: 1, width: Math.max(0.5, part * 100), height: 8 }));
    return el("tr", {}, el("td", { class: "name", text: r.key }),
      el("td", { class: "n", text: count(r.tokens[key]), title: exact(r.tokens[key]) }),
      el("td", { class: "n", text: Math.round(part * 100) + "%" }), el("td", { class: "bar" }, bar));
  });
  if (rows.length > 12) body.push(el("tr", {}, el("td", { class: "name", text: (rows.length - 12) + " more" }), el("td"), el("td"), el("td")));
  if (!rows.length) body.push(el("tr", {}, el("td", { text: "Nothing in this range" }), el("td"), el("td"), el("td")));
  document.getElementById(id).replaceChildren(el("thead", {}, head), el("tbody", {}, ...body));
}

function sessions(rep) {
  const head = el("tr", {}, el("th", { text: "Session" }), ...classes.map(([, name]) => el("th", { class: "n", text: name })), el("th", { text: "" }));
  const body = rep.rows.slice(0, 200).map((r) => {
    const name = el("td", { class: "name" }, el("div", { text: r.key }));
    const where = [r.engine, r.folder, notReported(r)].filter(Boolean).join(" · ");
    if (where) name.append(el("div", { class: "where", text: where }));
    const act = el("td");
    if (r.engine && !r.loop && !r.job) {
      const b = el("button", { type: "button", class: "button small", text: "Switch to it" });
      b.addEventListener("click", () => switchTo(r));
      act.append(b);
    }
    return el("tr", {}, name, ...classes.map(([key]) => el("td", { class: "n", text: count(r.tokens[key]), title: exact(r.tokens[key]) })), act);
  });
  if (!body.length) body.push(el("tr", {}, el("td", { text: "Nothing in this range" })));
  document.getElementById("sessions").replaceChildren(el("thead", {}, head), el("tbody", {}, ...body));
}

async function switchTo(row) {
  try {
    const res = await PL.post("/api/switch", { engine: row.engine, session: row.key });
    if (res.ok) PL.toast("Switched to " + row.key + " in Partyline.");
    else notice(res.text || "Could not switch to that session.", "fail");
  } catch (err) {
    notice("Could not reach Partyline: " + err.message);
  }
}

// engineKind colours an engine's status: reported, or plain for anything else.
function engineKind(s) { return s === "reported" ? "ok" : "neutral"; }

function engines(rep) {
  document.getElementById("engines").replaceChildren(...rep.engines.map((e) =>
    el("li", {}, el("span", { text: e.engine }), PL.status(e.status + (e.reason ? " (" + e.reason + ")" : ""), engineKind(e.status)))));
  const ix = rep.index;
  let text = ix.files_indexed + " of " + ix.files + " history files read.";
  if (ix.skipped_lines) text += " " + ix.skipped_lines + " lines too long to read were left out.";
  for (const u of ix.unreadable || []) text += " Could not be read, so not counted: " + u.file + " (" + u.reason + ").";
  for (const x of rep.excluded || []) text += " " + x.files + " left out: " + x.reason + ".";
  if (notReported(rep)) text += " Job " + notReported(rep) + ".";
  document.getElementById("index").textContent = text;
}

async function workerUsage(snapshot, period, timer, mine) {
  const section = document.getElementById("worker-usage");
  section.hidden = snapshot?.role !== "coordinator";
  if (section.hidden) return;
  const subtitle = document.getElementById("worker-period");
  const table = document.getElementById("worker-usage-table");
  const dates = new URLSearchParams({from:period.since, to:period.until});
  const data = await get("/api/machines/usage?" + dates, timer).catch(() => null);
  if (mine !== generation) return;
  table.replaceChildren();
  if (!data) { subtitle.textContent = "Worker usage unavailable for these dates."; return; }
  if (!data.rows?.length) { subtitle.textContent = "No workers shared usage for these dates."; return; }
  subtitle.textContent = data.from + " to " + data.to + " · Worker local days. Only the date filter applies. Includes shared jobs that can also appear in coordinated runs.";
  const names = new Map(snapshot.machines.map((m) => [m.id, m.name]));
  const keys = ["input", "cacheWrite", "cacheRead", "output"];
  const groups = new Map();
  for (const row of data.rows) {
    const id = JSON.stringify([row.worker, row.engine, row.model, row.role]);
    if (!groups.has(id)) groups.set(id, {worker:row.worker, engine:row.engine, model:row.model, role:row.role, missing:0, input:0, cacheWrite:0, cacheRead:0, output:0});
    const group = groups.get(id);
    for (const key of keys) group[key] += row.tokens[key];
    group.missing += row.missing;
  }
  const head = el("tr", {}, ...["Worker","Engine","Model","Work", ...classes.map(([, name]) => name),"Unreported"].map((text) => el("th", {scope:"col",text})));
  const body = [...groups.values()].map((row) => el("tr", {},
    el("th",{scope:"row", text:names.get(row.worker) || row.worker.slice(0,12)}),
    ...[row.engine,row.model,row.role].map((text) => el("td",{text})),
    ...keys.map((key) => el("td",{class:"n", text:row.missing && !row[key] ? "Unknown" : count(row[key]), title:row.missing ? "Incomplete token count" : exact(row[key])})),
    el("td",{class:"n", text:String(row.missing)})));
  table.replaceChildren(el("thead",{},head),el("tbody",{},...body));
}

function clusterUsage(data) {
  const section = document.getElementById("cluster-usage");
  const rows = data?.role === "coordinator" ? data.usage || [] : [];
  section.hidden = rows.length === 0;
  if (section.hidden) return;
  const names = new Map((data.machines || []).map((machine) => [machine.id, machine.name]));
  const keys = ["input", "cacheWrite", "cacheRead", "output"];
  const head = el("tr", {}, el("th", { scope: "col", text: "Machine" }),
    ...["Runs", ...classes.map(([, name]) => name), "Runs with unknown tokens"].map((name) =>
      el("th", { scope: "col", class: "n", text: name })));
  const body = rows.map((row) => el("tr", {},
    el("th", { scope: "row", text: names.get(row.worker) || row.worker }),
    el("td", { class: "n", text: String(row.runs) }),
    ...keys.map((key) => {
      const n = row.tokens?.[key];
      return el("td", { class: "n", text: n === undefined || row.runs === row.missing ? "Unknown" : count(n),
        title: n === undefined ? null : exact(n) });
    }),
    el("td", { class: "n", text: String(row.missing) })));
  document.getElementById("cluster-usage-table").replaceChildren(el("thead", {}, head), el("tbody", {}, ...body));
}

let shares = {};

// One request per refresh: the server reads the history once and answers with every view.
async function refresh(byTimer) {
  const mine = ++generation;
  byTimer = byTimer === true;
  try {
    await PL.session(byTimer);
    const cluster = get("/api/machines", byTimer).catch(() => null);
    const data = await get(pageQuery(), byTimer);
    cluster.then((snapshot) => { if (mine === generation) { clusterUsage(snapshot); return workerUsage(snapshot, data.reports.day, byTimer, mine); } });
    if (mine !== generation) return; // a newer refresh has started
    fresh();
    const { day, model, project, kind, session } = data.reports;
    for (const name of filterNames) fillOptions(form.elements[name], data.options[name]);
    shares = { "share-model": model, "share-project": project, "share-kind": kind };
    totals(day);
    dayCharts(day);
    for (const [id, rep] of Object.entries(shares)) share(id, rep);
    sessions(session);
    engines(day);
    if (day.index.state !== "complete") {
      notice("Still indexing: " + day.index.files_indexed + " of " + day.index.files + " history files read. The figures cover that much and will fill in.");
      setTimeout(() => refresh(true), 1500);
    } else {
      notice("");
    }
  } catch (err) {
    if (mine === generation) notice("Could not load usage: " + err.message + ". The page's server stops when it has not been used for a while: run `ptln usage --web` again for a new address.");
  }
}

form.addEventListener("change", () => refresh(false));
measure.addEventListener("change", () => { for (const [id, rep] of Object.entries(shares)) share(id, rep); });
document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(false); });
setInterval(() => { if (!document.hidden) refresh(true); }, 60000);
PL.nav("/");
refresh(false);
