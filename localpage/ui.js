// The local page's shared parts, as window.PL: every page builds its markup with these, so a
// header, a tab, a button or a dialog is made one way (docs/web-ui.md). It talks only to the
// server that served it, puts every value on the page as text, never as markup, and never opens
// the browser's own alert or confirm box. The functions without a DOM in them also load under Node, for
// _ui.test.js.
(function (root) {
  "use strict";

  // The pages in the nav, in order. A new page adds one line here.
  const pages = [
    { path: "/", name: "Usage" },
    { path: "/board", name: "Loops board" },
  ];

  // ago is how long ago, short: "4s", "3m", "2h", "5d".
  function ago(ms) {
    const s = Math.max(0, Math.round(ms / 1000));
    if (s < 60) return s + "s";
    if (s < 3600) return Math.floor(s / 60) + "m";
    if (s < 172800) return Math.floor(s / 3600) + "h";
    return Math.floor(s / 86400) + "d";
  }

  // swatch is the colour class of a repository's chip. Names given to swatches (a page's whole
  // list, sorted) take the six colours in turn, so up to six never share one; any other name gets
  // one from its letters, the same on every page.
  const assigned = new Map();
  function swatches(names) {
    assigned.clear();
    names.forEach((n, i) => assigned.set(n, "c" + (i % 6)));
  }
  function swatch(name) {
    if (assigned.has(name)) return assigned.get(name);
    let h = 0;
    for (const ch of String(name)) h = (h * 31 + ch.codePointAt(0)) >>> 0;
    return "c" + (h % 6);
  }

  const pure = { pages: pages, ago: ago, swatch: swatch, swatches: swatches };
  if (typeof document === "undefined") {
    if (typeof module === "object" && module.exports) module.exports = pure;
    return;
  }

  function el(tag, attrs, ...children) {
    const node = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v === null || v === undefined || v === false) continue;
      if (k === "text") node.textContent = v;
      else if (k === "class") node.className = v;
      else node.setAttribute(k, v === true ? "" : v);
    }
    node.append(...children.filter((c) => c !== null && c !== undefined && c !== false));
    return node;
  }

  // byTimer marks a request the page makes by itself, so that a tab left open does not keep the
  // server up: only what a person does on the page counts as use.
  async function get(url, byTimer) {
    const res = await fetch(url, { credentials: "same-origin", cache: "no-store", headers: byTimer ? { "X-Partyline-Timer": "1" } : {} });
    if (!res.ok) throw new Error((await res.text()).trim() || "request refused");
    return res.json();
  }

  let token = "";
  async function session(byTimer) {
    if (!token) token = (await get("/api/session", byTimer)).token;
    return token;
  }

  // post sends a change with the page's token; it resolves to { ok, text } and never throws for a refusal.
  async function post(url, body) {
    const res = await fetch(url, {
      method: "POST", credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-Partyline-Token": await session(false) },
      body: JSON.stringify(body),
    });
    return { ok: res.ok, status: res.status, text: (await res.text()).trim() };
  }

  // nav fills the page's <nav class="tabs"> and marks the current page.
  function nav(current) {
    const n = document.querySelector("nav.tabs");
    if (!n) return;
    n.replaceChildren(...pages.map((p) => el("a", { href: p.path, "aria-current": p.path === current ? "page" : null, text: p.name })));
  }

  // notice shows text in the page's #notice (role=status), or hides it when text is empty.
  function notice(text, kind) {
    const n = document.getElementById("notice");
    if (!n) return;
    n.textContent = text || "";
    n.className = "notice" + (kind ? " " + kind : "");
    n.hidden = !text;
  }

  // toast says something for a few seconds in the corner.
  function toast(text, kind) {
    let box = document.querySelector(".toasts");
    if (!box) document.body.append(box = el("div", { class: "toasts", role: "status", "aria-live": "polite" }));
    const t = el("div", { class: "toast" + (kind ? " " + kind : ""), text: text });
    box.append(t);
    setTimeout(() => t.remove(), 4000);
  }

  // confirm asks in the page and resolves to true or false. Escape and the backdrop say no.
  function confirm(opts) {
    return new Promise((resolve) => {
      const yes = el("button", { type: "button", class: "button " + (opts.danger ? "danger" : "primary"), text: opts.ok || "OK" });
      const no = el("button", { type: "button", class: "button", text: opts.cancel || "Cancel" });
      const d = el("dialog", { class: "dialog", "aria-labelledby": "pl-dialog-title" },
        el("div", { class: "dialog-body" }, el("h2", { id: "pl-dialog-title", text: opts.title }), opts.body ? el("p", { text: opts.body }) : null),
        el("div", { class: "dialog-actions" }, no, yes));
      let answer = false;
      yes.addEventListener("click", () => { answer = true; d.close(); });
      no.addEventListener("click", () => d.close());
      d.addEventListener("click", (e) => { if (e.target === d) d.close(); });
      d.addEventListener("close", () => { d.remove(); resolve(answer); });
      document.body.append(d);
      d.showModal();
      no.focus();
    });
  }

  // segmented fills a .segmented box with one button per choice and calls pick(value) on a press.
  function segmented(box, choices, value, pick) {
    box.replaceChildren(...choices.map((c) => {
      const b = el("button", { type: "button", "aria-pressed": String(c.value === value), text: c.label });
      b.addEventListener("click", () => pick(c.value));
      return b;
    }));
  }

  // tag and status: a word in a box, and a dot and a word. kind is ok, warn, fail, neutral, accent or work.
  function tag(text, kind) { return el("span", { class: "tag " + (kind || ""), text: text }); }
  function status(text, kind) { return el("span", { class: "status " + (kind || ""), text: text }); }
  function chip(name) { return el("span", { class: "chip", title: name }, el("span", { class: "sw " + swatch(name) }), el("span", { class: "name", text: name })); }
  function empty(title, text) { return el("div", { class: "empty" }, el("strong", { text: title }), text || ""); }

  // freshness keeps the header's "Live · 4s ago" current; call the returned function on each load,
  // and its pause(text) while the page holds its refresh (pause("") when it resumes).
  function freshness() {
    const box = document.querySelector(".freshness");
    let at = 0, paused = "";
    const draw = () => {
      if (box && paused) {
        box.classList.add("stale");
        box.lastElementChild.textContent = paused;
        return;
      }
      if (!box || !at) return;
      const late = Date.now() - at > 60000;
      box.classList.toggle("stale", late);
      box.lastElementChild.textContent = (late ? "Last read " : "Live · ") + ago(Date.now() - at) + " ago";
    };
    setInterval(draw, 1000);
    const mark = () => { at = Date.now(); draw(); };
    mark.pause = (text) => { paused = text || ""; draw(); };
    return mark;
  }

  root.PL = Object.assign({ el, get, session, post, nav, notice, toast, confirm, segmented, tag, status, chip, empty, freshness }, pure);
})(typeof globalThis !== "undefined" ? globalThis : this);
