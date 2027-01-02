// The local page's shared parts, as window.PL: every page builds its markup with these, so a
// header, a tab, a button or a dialog is made one way (docs/web-ui.md). It talks only to the
// server that served it, puts every value on the page as text, never as markup, and never opens
// the browser's own alert or confirm box. The functions without a DOM in them also load under Node, for
// _ui.test.js.
(function (root) {
  "use strict";

  // The pages in the nav, in order. A new page adds one line here.
  const pages = [
    { path: "/overview", name: "Inbox" },
    { path: "/sessions", name: "Sessions" },
    { path: "/sessions/left", name: "Left running" },
    { path: "/board", name: "Loops" },
    { path: "/jobs", name: "Jobs" },
    { path: "/machines", name: "Machines" },
    { path: "/", name: "Usage" },
    { path: "/previews", name: "Previews" },
    { path: "/settings", name: "Settings" },
    { path: "/boundaries", name: "Boundaries" },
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
    const brand = el("a", { class: "wordmark", href: "/overview", text: "Partyline" });
    if (!n.parentElement.querySelector(".wordmark")) n.before(brand);
    const sections = [
      ["Inbox", ["/overview"]], ["Work", ["/sessions", "/sessions/left", "/board", "/jobs", "/previews"]],
      ["Usage", ["/"]], ["Admin", ["/machines", "/settings", "/boundaries"]],
    ];
    n.replaceChildren(...sections.map(([text, paths]) =>
      el("a", { href: paths[0], "aria-current": paths.includes(current) ? "page" : null, text })));
    const paths = sections.find(([, group]) => group.includes(current))?.[1];
    if (paths?.length > 1) {
      const links = paths.map(path => el("a", { href: path, "aria-current": path === current ? "page" : null,
        text: pages.find(p => p.path === path).name }));
      n.parentElement.after(el("nav", { class: "tabs subnav", "aria-label": "Section" }, ...links));
    }
    const theme = el("button", { type: "button", class: "button scheme" });
    function setTheme(dark) {
      document.documentElement.dataset.theme = dark ? "dark" : "light";
      theme.textContent = dark ? "Light mode" : "Dark mode";
    }
    let dark = false;
    try { dark = localStorage.getItem("pl-theme") === "dark"; } catch (_) {}
    setTheme(dark);
    theme.addEventListener("click", () => {
      setTheme(document.documentElement.dataset.theme !== "dark");
      try { localStorage.setItem("pl-theme", document.documentElement.dataset.theme); } catch (_) {}
    });
    n.after(theme);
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

  // codeConfirm shows a code the server issued for one decision, large, and asks for it typed
  // back; it resolves to what was typed, or "" when the person cancels (Escape, the backdrop,
  // Cancel). The server checks the code; the page only carries it.
  function codeConfirm(opts) {
    return new Promise((resolve) => {
      const input = el("input", { type: "text", class: "text-input code-input", inputmode: "numeric", autocomplete: "off",
        maxlength: String((opts.code || "").length || 4), "aria-label": "Type the code" });
      const yes = el("button", { type: "button", class: "button " + (opts.danger ? "danger" : "primary"), text: opts.ok || "Confirm" });
      const no = el("button", { type: "button", class: "button", text: opts.cancel || "Cancel" });
      const d = el("dialog", { class: "dialog", "aria-labelledby": "pl-dialog-title" },
        el("div", { class: "dialog-body" }, el("h2", { id: "pl-dialog-title", text: opts.title }), opts.body ? el("p", { text: opts.body }) : null,
          el("div", { class: "code-big", text: opts.code || "" }), el("label", { class: "field" }, "Type the code", input)),
        el("div", { class: "dialog-actions" }, no, yes));
      let answer = "";
      const take = () => { answer = input.value.trim(); d.close(); };
      yes.addEventListener("click", take);
      input.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); take(); } });
      no.addEventListener("click", () => d.close());
      d.addEventListener("click", (e) => { if (e.target === d) d.close(); });
      d.addEventListener("close", () => { d.remove(); resolve(answer); });
      document.body.append(d);
      d.showModal();
      input.focus();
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

  // choose asks in the page for one of a few actions and resolves to its value, or "" when the
  // person cancels (Escape, the backdrop, Cancel). Each choice is { value, label, danger, primary }.
  function choose(opts) {
    return new Promise((resolve) => {
      let answer = "";
      const d = el("dialog", { class: "dialog", "aria-labelledby": "pl-dialog-title" });
      const buttons = (opts.choices || []).map((c) => {
        const b = el("button", { type: "button", class: "button" + (c.danger ? " danger" : c.primary ? " primary" : ""), text: c.label });
        b.addEventListener("click", () => { answer = c.value; d.close(); });
        return b;
      });
      const no = el("button", { type: "button", class: "button ghost", text: opts.cancel || "Cancel" });
      no.addEventListener("click", () => d.close());
      d.append(el("div", { class: "dialog-body" }, el("h2", { id: "pl-dialog-title", text: opts.title }), opts.body ? el("p", { text: opts.body }) : null),
        el("div", { class: "dialog-actions" }, no, ...buttons));
      d.addEventListener("click", (e) => { if (e.target === d) d.close(); });
      d.addEventListener("close", () => { d.remove(); resolve(answer); });
      document.body.append(d);
      d.showModal();
      no.focus();
    });
  }

  // pills fills a .pills box with one toggle per choice ({ value, label }); selected is the values
  // pressed. toggle(value) is called on a press; remove, when given, adds a × that calls it instead.
  function pills(box, choices, selected, toggle, opts) {
    const o = opts || {};
    box.replaceChildren(...choices.map((c) => {
      const b = el("button", { type: "button", class: "pill" + (o.mono ? " mono" : ""), "aria-pressed": String(selected.includes(c.value)), text: c.label });
      if (o.remove) {
        b.setAttribute("aria-label", "Remove " + c.label);
        b.append(el("span", { class: "x", "aria-hidden": "true", text: "×" }));
        b.addEventListener("click", () => o.remove(c.value));
      } else {
        b.addEventListener("click", () => toggle(c.value));
      }
      return b;
    }));
  }

  // Native checkbox with a visible reason when disabled; labels wrap on narrow screens.
  function checkbox(label, checked, change, reason, key) {
    const input = el("input", { type: "checkbox", disabled: !!reason, "data-focus": key || label });
    input.checked = checked;
    input.addEventListener("change", () => change(input.checked));
    return el("label", { class: "check-row" }, input, el("span", {}, label,
      reason ? el("span", { class: "help", text: reason }) : null));
  }

  // Restore focus after a controlled list redraw, preserving keyboard navigation.
  function keepFocus(box) {
    const active = document.activeElement;
    const key = active && active.getAttribute("data-focus");
    return () => {
      if (!key || active.isConnected) return;
      const replacement = [...box.querySelectorAll("[data-focus]")].find((n) => n.getAttribute("data-focus") === key);
      if (replacement) replacement.focus();
    };
  }

  // A disclosure keeps the trigger in place, with its state exposed to assistive technology.
  function collapse(button, content) {
    button.addEventListener("click", () => {
      content.hidden = !content.hidden;
      button.setAttribute("aria-expanded", String(!content.hidden));
      button.textContent = content.hidden ? "Edit" : "Close";
    });
  }

  // switchRow is a named on/off switch with a line under the name; a locked one cannot change.
  function switchRow(name, sub, on, change, locked) {
    const sw = el("button", { type: "button", class: "switch", "data-focus": "switch:" + name, role: "switch", "aria-checked": String(!!on), "aria-label": name, disabled: !!locked });
    if (!locked) sw.addEventListener("click", () => change(sw.getAttribute("aria-checked") !== "true"));
    return el("div", { class: "switch-row" }, el("div", {}, el("div", { text: name }), sub ? el("div", { class: "sub", text: sub }) : null), sw);
  }

  // verb is what a plan does to a session, as a small coloured word: restart, close or leave.
  function verb(action) { return el("span", { class: "verb " + action, text: action }); }

  // kv is a definition list of [term, value] pairs; a value may be a node.
  function kv(pairs) {
    const dl = el("dl", { class: "kv" });
    for (const [k, v] of pairs) dl.append(el("dt", { text: k }), el("dd", {}, v));
    return dl;
  }

  // complete gives a text input a list of completions under it: ask(text) resolves to
  // [{ value, note }]; ↑↓ move, Tab takes the one marked, ⏎ and Escape close it (⏎ is left to the
  // page). pick(value, method) after one is taken (method is "pointer" or "tab"). It asks only once something is typed, never on focus.
  function complete(input, ask, pick) {
    const wrap = input.parentElement;
    wrap.classList.add("complete");
    const list = el("div", { class: "dropdown", role: "listbox", hidden: true });
    wrap.append(list);
    input.setAttribute("autocomplete", "off");
    let items = [], at = 0, seq = 0;
    const draw = () => {
      list.replaceChildren(...items.map((it, i) => {
        const o = el("div", { role: "option", "aria-selected": String(i === at) }, el("span", { text: it.value }), el("span", { text: it.note || "" }));
        o.addEventListener("mousedown", (e) => { e.preventDefault(); take(i, "pointer"); });
        return o;
      }));
      list.hidden = items.length === 0;
    };
    const take = (i, method) => {
      if (!items[i]) return;
      input.value = items[i].value;
      items = [];
      draw();
      if (pick) pick(input.value, method);
      refresh();
    };
    const refresh = async () => {
      const mine = ++seq;
      let got = [];
      try { got = await ask(input.value); } catch (err) { got = []; }
      if (mine !== seq || document.activeElement !== input) return; // a later key, or focus left
      items = got; at = 0; draw();
    };
    input.addEventListener("input", refresh);
    input.addEventListener("blur", () => { items = []; draw(); });
    input.addEventListener("keydown", (e) => {
      if (list.hidden) return;
      if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); at = (at + (e.key === "ArrowDown" ? 1 : items.length - 1)) % items.length; draw(); }
      else if (e.key === "Tab") { e.preventDefault(); take(at, "tab"); }
      else if (e.key === "Enter") { items = []; draw(); } // ⏎ is the page's: what was typed stands
      else if (e.key === "Escape") { e.preventDefault(); items = []; draw(); }
    });
  }

  root.PL = Object.assign({ keepFocus, checkbox, collapse, el, get, session, post, nav, notice, toast, confirm, codeConfirm, choose, segmented, pills, switchRow, verb, kv, complete, tag, status, chip, empty, freshness }, pure);
})(typeof globalThis !== "undefined" ? globalThis : this);
