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
let headerToken = "";
let generation = 0;

function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (k === "text") node.textContent = v;
    else if (k === "class") node.className = v;
    else node.setAttribute(k, v);
  }
  node.append(...children);
  return node;
}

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

// A cost cell. No price is blank, never $0.00; a sum that leaves unpriced tokens out is marked
// with +; a figure the engine reported says so.
function dollars(c) {
  if (!c || c.cost === null || c.cost === undefined) return "";
  let text = c.cost > 0 && c.cost < 0.005 ? "<$0.01" : "$" + c.cost.toFixed(2);
  if (c.unpriced_tokens) text += "+";
  if (c.cost_source === "reported") text += " reported";
  return text;
}

function unpriced(c) {
  const u = c && c.unpriced_tokens;
  if (!u) return "";
  return "Unpriced and left out: " + classes.map(([key, name]) => count(u[key]) + " " + name.toLowerCase()).join(", ") + ".";
}

function costCell(c) {
  return el("td", { class: "n", text: dollars(c), title: unpriced(c) });
}

function pageQuery() {
  const p = new URLSearchParams({ since: form.elements.since.value });
  for (const name of filterNames) {
    const v = form.elements[name].value;
    if (v) p.set(name, v);
  }
  return "/api/page?" + p.toString();
}

// byTimer marks a request the page makes by itself, so that a tab left open does not keep the
// server up: only what a person does on the page counts as use.
async function get(url, byTimer) {
  const res = await fetch(url, { credentials: "same-origin", cache: "no-store", headers: byTimer ? { "X-Partyline-Timer": "1" } : {} });
  if (!res.ok) throw new Error((await res.text()).trim() || "request refused");
  return res.json();
}

function notice(text) {
  const n = document.getElementById("notice");
  n.textContent = text;
  n.hidden = !text;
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
    return el("div", { class: "card " + key },
      el("div", { class: "name", text: name }),
      el("div", { class: "value", text: count(now), title: exact(now) }),
      el("div", { class: "change" + dir, text: change }));
  });
  const cost = rep.total_cost, was = rep.previous_cost;
  let note = unpriced(cost) || "Every token in this range has a price.";
  if (cost.cost === null) note = "No price is known for these models, so no cost is shown. " + unpriced(cost);
  if (cost.reported_cost) note += " $" + cost.reported_cost.toFixed(2) + " of it was reported by the engine.";
  if (cost.cost !== null && was.cost) note += " The period before: " + dollars(was) + ".";
  cards.push(el("div", { class: "card cost" },
    el("div", { class: "name", text: rep.prices.label + " cost" }),
    el("div", { class: "value", text: dollars(cost) || "unpriced" }),
    el("div", { class: "change", text: note })));
  document.getElementById("totals").replaceChildren(...cards);
  document.getElementById("prices").textContent = "Cost is " + rep.prices.label + ": what these tokens would cost per token, not a bill. " +
    (rep.prices.recorded ? "Price table recorded " + rep.prices.recorded + "." : rep.prices.entries ? "Prices come from your settings." : "The price table shipped with this version is empty.") +
    " `ptln usage prices` prints it." +
    ((rep.prices.ignored || []).length ? " Ignored in your settings: " + rep.prices.ignored.join("; ") + "." : "");
  document.getElementById("range").textContent = rep.since + " to " + rep.until + ", local days (UTC" + rep.utc_offset + ")";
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

  const head = el("tr", {}, el("th", { text: "Day" }), ...classes.map(([, name]) => el("th", { class: "n", text: name })), el("th", { class: "n", text: "Cost" }));
  const body = rep.rows.map((d) => el("tr", {}, el("td", { text: d.key }),
    ...classes.map(([key]) => el("td", { class: "n", text: count(d.tokens[key]), title: exact(d.tokens[key]) })), costCell(d)));
  document.getElementById("days-table").replaceChildren(el("thead", {}, head), el("tbody", {}, ...body));
}

function share(id, rep) {
  const key = measure.value;
  const rows = rep.rows.filter((r) => r.tokens[key] > 0).sort((a, b) => b.tokens[key] - a.tokens[key]);
  const sum = rows.reduce((n, r) => n + r.tokens[key], 0);
  const head = el("tr", {}, el("th", { text: "Name" }), el("th", { class: "n", text: "Tokens" }), el("th", { class: "n", text: "Share" }), el("th", { class: "n", text: "Cost" }), el("th", { text: "" }));
  const body = rows.slice(0, 12).map((r) => {
    const part = r.tokens[key] / sum;
    const bar = svg("svg", { viewBox: "0 0 100 10", preserveAspectRatio: "none", "aria-hidden": "true" });
    bar.append(svg("rect", { class: "track", x: 0, y: 3, width: 100, height: 4 }), svg("rect", { class: key, x: 0, y: 1, width: Math.max(0.5, part * 100), height: 8 }));
    return el("tr", {}, el("td", { class: "name", text: r.key }),
      el("td", { class: "n", text: count(r.tokens[key]), title: exact(r.tokens[key]) }),
      el("td", { class: "n", text: Math.round(part * 100) + "%" }), costCell(r), el("td", { class: "bar" }, bar));
  });
  if (rows.length > 12) body.push(el("tr", {}, el("td", { class: "name", text: (rows.length - 12) + " more" }), el("td"), el("td"), el("td"), el("td")));
  if (!rows.length) body.push(el("tr", {}, el("td", { text: "Nothing in this range" }), el("td"), el("td"), el("td"), el("td")));
  document.getElementById(id).replaceChildren(el("thead", {}, head), el("tbody", {}, ...body));
}

function sessions(rep) {
  const head = el("tr", {}, el("th", { text: "Session" }), ...classes.map(([, name]) => el("th", { class: "n", text: name })), el("th", { class: "n", text: "Cost" }), el("th", { text: "" }));
  const body = rep.rows.slice(0, 200).map((r) => {
    const name = el("td", { class: "name" }, el("div", { text: r.key }));
    const where = [r.engine, r.folder].filter(Boolean).join(" · ");
    if (where) name.append(el("div", { class: "where", text: where }));
    const act = el("td");
    if (r.engine && !r.loop && !r.job) {
      const b = el("button", { type: "button", text: "Switch to it" });
      b.addEventListener("click", () => switchTo(r));
      act.append(b);
    }
    return el("tr", {}, name, ...classes.map(([key]) => el("td", { class: "n", text: count(r.tokens[key]), title: exact(r.tokens[key]) })), costCell(r), act);
  });
  if (!body.length) body.push(el("tr", {}, el("td", { text: "Nothing in this range" })));
  document.getElementById("sessions").replaceChildren(el("thead", {}, head), el("tbody", {}, ...body));
}

async function switchTo(row) {
  try {
    const res = await fetch("/api/switch", {
      method: "POST", credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-Partyline-Token": headerToken },
      body: JSON.stringify({ engine: row.engine, session: row.key }),
    });
    const text = (await res.text()).trim();
    notice(res.ok ? "Switched to " + row.key + " in Partyline." : text || "Could not switch to that session.");
  } catch (err) {
    notice("Could not reach Partyline: " + err.message);
  }
}

function engines(rep) {
  document.getElementById("engines").replaceChildren(...rep.engines.map((e) =>
    el("li", {}, el("span", { text: e.engine + " " }), el("span", { class: "status", text: e.status + (e.reason ? " (" + e.reason + ")" : "") }))));
  const ix = rep.index;
  let text = ix.files_indexed + " of " + ix.files + " history files read.";
  if (ix.skipped_lines) text += " " + ix.skipped_lines + " lines too long to read were left out.";
  for (const u of ix.unreadable || []) text += " Could not be read, so not counted: " + u.file + " (" + u.reason + ").";
  for (const x of rep.excluded || []) text += " " + x.files + " left out: " + x.reason + ".";
  document.getElementById("index").textContent = text;
}

let shares = {};

// One request per refresh: the server reads the history once and answers with every view.
async function refresh(byTimer) {
  const mine = ++generation;
  byTimer = byTimer === true;
  try {
    if (!headerToken) headerToken = (await get("/api/session", byTimer)).token;
    const data = await get(pageQuery(), byTimer);
    if (mine !== generation) return; // a newer refresh has started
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
refresh(false);
