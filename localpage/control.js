(function (root) {
  "use strict";

  function localHref(value) {
    if (typeof value !== "string" || value[0] !== "/" || /[\\\x00-\x20]/.test(value) || value.startsWith("//")) return "";
    return value;
  }

  function millis(value) {
    const n = Date.parse(value);
    return /^0{3}1-/.test(value) || !Number.isFinite(n) ? null : n;
  }

  function label(value) {
    const text = String(value || "").replace(/[_-]/g, " ");
    return text ? text[0].toUpperCase() + text.slice(1) : "Unknown";
  }

  function tone(value) {
    const text = label(value).toLowerCase();
    if (/fail|denied|cancel|rejected|error/.test(text)) return "fail";
    if (/unavailable|check login|wait|pend|offline|block|pause|sign in|missing|expired|limit|drain|approval|unknown|unreachable/.test(text)) return "warn";
    if (/running|build|review|queued|claim/.test(text)) return "work";
    if (/signed in|succeed|complet|deliver|ready|approv|answer|online|connected|verified/.test(text)) return "ok";
    return "";
  }

  const pure = { localHref, millis, label, tone };
  if (typeof document === "undefined") {
    if (typeof module === "object") module.exports = pure;
    return;
  }

  const { el, empty, notice, tag } = PL;
  const routes = {
    "/overview": { title: "Review inbox", render: "overview", live: true },
    "/jobs": { title: "Jobs", render: "jobs", live: true },
    "/machines": { title: "Machines", render: "machines", live: true },
    "/settings": { title: "Settings", render: "settings" },
    "/previews": { title: "Previews", render: "previews", live: true },
    "/sessions": { title: "Sessions", render: "sessions", live: true },
    "/sessions/left": { title: "Left running", render: "left", live: true },
  };
  const current = routes[location.pathname];
  const target = document.getElementById("content");
  const reload = document.getElementById("refresh");
  const headerContext = document.getElementById("context");
  const params = new URLSearchParams(location.search);
  const fresh = PL.freshness();
  let generation = 0;
  let previous = "";
  let changing = 0;

  function time(value) {
    const instant = millis(value);
    if (instant === null) return "Unknown";
    const d = new Date(instant);
    return el("time", { datetime: d.toISOString(), title: d.toLocaleString(), text: d.toLocaleString(undefined, {
      month: "short", day: "numeric", hour: "numeric", minute: "2-digit",
    }) });
  }

  function badge(value) { return tag(label(value), tone(value)); }

  function details(title, trailing, ...children) {
    return el("details", { class: "record" },
      el("summary", {}, el("span", { class: "record-title", text: title }), trailing),
      el("div", { class: "record-body" }, ...children));
  }

  function panel(title, trailing, ...children) {
    return el("section", { class: "panel control-panel" },
      el("header", { class: "control-panel-header" }, el("h2", { text: title }), trailing), ...children);
  }

  function listPanel(title, records, emptyTitle) {
    return panel(title, el("span", { class: "control-count", text: String(records.length) }),
      records.length ? el("div", { class: "record-list" }, ...records) : empty(emptyTitle));
  }

  function fields(entries) {
    return el("dl", { class: "record-fields" }, ...entries
      .filter(([, value]) => value !== null && value !== undefined && value !== "")
      .map(([key, value]) => el("div", {}, el("dt", { text: key }),
        el("dd", {}, typeof value === "number" ? String(value) : value))));
  }

  function link(href, text, button) {
    const path = localHref(href);
    return path ? el("a", { href: path, class: button ? "button" : "control-link", text }) : null;
  }

  function action(text, handler, kind) {
    const button = el("button", { type: "button", class: "button " + (kind || ""), text });
    button.addEventListener("click", () => handler(button));
    return button;
  }

  function decode(text) {
    try { return JSON.parse(text); } catch (_) { return null; }
  }

  async function post(url, body) {
    changing++;
    try {
      const response = await PL.post(url, body);
      const result = decode(response.text);
      if (response.ok) return result;
      const text = result?.error || response.text || "The change could not be completed.";
      throw Object.assign(new Error(text), { status: response.status });
    } finally {
      changing--;
    }
  }

  function failure(error) {
    notice(error.message || "Could not reach Partyline.", "fail");
  }

  function asList(value) { return Array.isArray(value) ? value : []; }

  function interacting() {
    return changing || document.querySelector("dialog[open]") || target.contains(document.activeElement) || target.querySelector("[data-draft]");
  }

  async function refresh(timer = false, force = false) {
    if (!current) return;
    if (timer && (document.hidden || interacting())) return;
    const version = ++generation;
    const section = Control[current.render];
    if (!timer) {
      reload.disabled = true;
      notice("");
    }
    try {
      const data = await (section.load || PL.get)("/api" + location.pathname, timer);
      if (version !== generation || (timer && interacting())) return;
      const snapshot = JSON.stringify(data, (key, value) => key === "updated_at" ? undefined : value);
      if (snapshot !== previous || force) {
        const focused = document.activeElement?.closest?.("details[data-record]");
        const expanded = new Set([...target.querySelectorAll("details[open][data-record]")]
          .map((element) => element.dataset.record));
        const region = section.render(data);
        let restore;
        region.querySelectorAll("details[data-record]").forEach((record) => {
          if (expanded.has(record.dataset.record)) record.open = true;
          if (focused?.dataset.record === record.dataset.record) restore = record.querySelector("summary");
        });
        previous = snapshot;
        target.replaceChildren(region);
        section.mounted?.(region, timer);
        restore?.focus();
      }
      target.querySelectorAll("[data-started]").forEach((node) => {
        node.textContent = PL.ago(Date.now() - Number(node.dataset.started));
      });
      headerContext.textContent = data.host || data.name || section.context || "";
      fresh.pause("");
      fresh();
    } catch (_) {
      if (version !== generation) return;
      fresh.pause("Refresh failed");
      if (!previous) target.replaceChildren(empty("Could not load this page", "Refresh to try again."));
      notice("Could not read the latest data from Partyline." + (previous ? " Showing the last response." : ""), "fail");
    } finally {
      if (version === generation) {
        reload.disabled = false;
        target.setAttribute("aria-busy", "false");
      }
    }
  }

  const Control = Object.assign({
    el, badge, time, details, panel, listPanel, fields, link, action, asList, post, failure, refresh, params,
  }, pure);
  root.Control = Control;
  if (!current) return;
  PL.nav(location.pathname);
  document.title = "Partyline · " + current.title;
  document.getElementById("title").textContent = current.title;
  reload.addEventListener("click", () => refresh(false, true));
  document.addEventListener("DOMContentLoaded", () => {
    refresh();
    if (current.live) setInterval(() => refresh(true), 15000);
  });
})(globalThis);
