// The Boundaries page: the list, and the parts the form (boundaryform.js) and one boundary's page
// (boundarydetail.js) share. It talks only to the server that served it and puts every value on
// the page as text. Every change goes plan first: the server answers with what the change will
// do and an id, the page shows it and asks in its own dialog, and the change is sent with that id.
// A plan that changed in between comes back new, and is shown again instead of done.
"use strict";

const BV = window.partylineBoundariesView;
const BP = {}; // the parts the other two files use
window.partylineBoundaries = BP;
{
  const { el } = PL;
  const nextKey = "ptln-boundaries-next";

  // send posts a change and reads the JSON answer; error is a refusal's words, verbatim.
  BP.send = async function (url, body) {
    const res = await PL.post(url, body);
    let data = null;
    try { data = JSON.parse(res.text); } catch (err) { data = null; }
    return { ok: res.ok, status: res.status, data: data || {}, error: res.ok ? "" : BV.errorText(res.text) };
  };

  // later carries a note (and what to open) to the next view, across the page load.
  BP.later = function (v) { try { sessionStorage.setItem(nextKey, JSON.stringify(v)); } catch (err) { /* private window */ } };
  BP.takeLater = function () {
    try {
      const v = JSON.parse(sessionStorage.getItem(nextKey) || "null");
      sessionStorage.removeItem(nextKey);
      return v || {};
    } catch (err) { return {}; }
  };
  BP.go = function (view, b, note) { BP.later(note || {}); location.href = BV.href(view, b); };

  BP.header = function (eyebrow, title, meta) {
    document.getElementById("eyebrow").textContent = eyebrow;
    document.getElementById("title").textContent = title;
    document.getElementById("meta").textContent = meta;
    document.title = "Partyline · " + title;
  };

  // stepList draws a plan's steps under their headings.
  BP.stepList = function (plan, here, elsewhere) {
    const ul = el("ul", { class: "steps" });
    for (const g of BV.steps(plan, here, elsewhere)) {
      ul.append(el("li", { class: "where", text: g.heading }));
      for (const s of g.steps) {
        ul.append(el("li", {}, PL.verb(s.action), el("b", { text: s.session.ref + " " + s.session.title }), " · " + s.why,
          s.working ? el("span", { class: "dim", text: " · working now: this ends its turn" }) : null));
      }
    }
    return ul;
  };

  // planFlow asks for a plan, shows it in box with its buttons, and does it once confirmed in the
  // page's dialog. actions: [{ label, primary, later }]. after(answer) runs once it was done.
  BP.planFlow = async function (o) {
    const res = await BP.send(o.planUrl, o.body);
    if (!res.ok) { PL.notice(res.error, "fail"); return; }
    PL.notice("");
    show(res.data.head, res.data.plan);
    function show(head, plan) {
      const box = el("div", { class: "decide", role: "group", "aria-label": head }, el("h3", { text: head }));
      if (plan.folder) box.append(el("p", {}, "Adds the folder ", el("span", { class: "mono", text: BV.tilde(plan.folder, BP.home) }), " to " + plan.boundary + ", with every session in it."));
      if (plan.refused) {
        box.append(el("p", { class: "refused", text: "Not possible: " + plan.refused + "." }));
        if (plan.advice) box.append(el("p", { text: plan.advice }));
      } else if ((plan.steps || []).length) {
        box.append(BP.stepList(plan, o.here || "In this boundary", o.elsewhere || "Elsewhere"));
      } else if (!plan.folder) {
        box.append(el("p", { text: "Nothing to do." }));
      }
      if (plan.folder && !plan.refused) box.append(el("p", { class: "dim", text: "Off in " + BV.tilde(plan.folder, BP.home) + " from now on: " + (BP.offShort || "") + "." }));
      const row = el("div", { class: "actions" });
      if (BV.acts(plan)) {
        for (const a of o.actions) {
          const b = el("button", { type: "button", class: "button" + (a.primary ? " primary" : ""), text: a.label });
          b.addEventListener("click", () => run(head, plan, a));
          row.append(b);
        }
      }
      const cancel = el("button", { type: "button", class: "button ghost", text: BV.acts(plan) ? "Cancel" : "Close" });
      cancel.addEventListener("click", () => { o.box.replaceChildren(); if (o.cancel) o.cancel(); });
      row.append(cancel);
      box.append(row);
      o.box.replaceChildren(box);
    }
    async function run(head, plan, a) {
      const sure = await PL.confirm({ title: head, body: BV.counts(plan) + ". Plan " + plan.id + ": done only while it is still this plan.", ok: a.label });
      if (!sure) return;
      const r = await BP.send(o.doUrl, Object.assign({}, o.body, { plan: plan.id, later: !!a.later }));
      if (r.data.changed && r.data.plan) {
        PL.notice(r.error, "");
        show(head, r.data.plan);
        return;
      }
      if (!r.ok) {
        PL.notice(r.error, "fail");
        if (r.data.plan) show(head, r.data.plan);
        return;
      }
      o.box.replaceChildren();
      PL.toast(r.data.note || "Done.", r.data.done === false ? "fail" : "");
      if (r.data.done === false) PL.notice(r.data.note, "fail");
      if (o.after) o.after(r.data);
    }
  };

  // removal shows what a removal does in the page's dialog and does it once confirmed, showing the
  // new text instead when it changed in between.
  BP.removal = async function (planUrl, doUrl, body, okLabel) {
    let res = await BP.send(planUrl, body);
    while (res.ok && res.data.removal) {
      const rm = res.data.removal;
      if (!await PL.confirm({ title: rm.head, body: rm.text, ok: okLabel, danger: true })) return null;
      const done = await BP.send(doUrl, Object.assign({}, body, { plan: rm.id }));
      if (done.data.changed && done.data.removal) { PL.notice(done.error, ""); res = { ok: true, data: done.data }; continue; }
      if (!done.ok) { PL.notice(done.error, "fail"); return null; }
      return done.data;
    }
    if (!res.ok) PL.notice(res.error, "fail");
    return null;
  };

  // hiddenOK asks before a hidden folder (one whose path has a part starting with a dot) is
  // added: it usually holds a program's own files, not a project.
  BP.hiddenOK = async function (path) {
    if (!BV.hidden(path)) return true;
    return PL.confirm({ title: "Add a hidden folder?", body: path.trim() + " is hidden: it usually holds a program's own files or keys, not a project. Add it to the boundary anyway?", ok: "Add it" });
  };

  // folderInput gives a text input folder completion, inside the home folder only.
  BP.folderInput = function (input, pick) {
    PL.complete(input, async (q) => {
      const got = await PL.get("/api/boundaries/folders?q=" + encodeURIComponent(q));
      return got.folders.map((f) => ({ value: f.path }));
    }, pick);
  };

  // lockIcon is a small padlock, drawn by the stylesheet, so it looks the same on every system.
  function lockIcon() { return el("span", { class: "lock", "aria-hidden": "true" }, el("i")); }

  function listRow(b) {
    const st = BV.status(b);
    const allowed = el("td", { class: "allowed" }, el("div", { text: (b.engines || []).join(", ") || "no engine" }),
      el("div", { class: "sub mono", text: ((b.models || []).join(", ") || "no model") + (b.default_model ? " · starts " + b.default_model : "") }));
    const name = el("a", { href: BV.href("detail", b.key), class: "name" }, lockIcon(), el("span", { text: b.name }));
    return el("tr", {},
      el("td", {}, name, el("div", { class: "sub phone-only", text: (b.folders || []).map((f) => BV.tilde(f, BP.home)).join(", ") })),
      el("td", { class: "folders" }, ...(b.folders.length ? b.folders.map((f) => el("div", { class: "mono path", text: BV.tilde(f, BP.home) })) : [el("span", { class: "dim", text: "no folder yet" })])),
      allowed,
      el("td", { class: "mcp dim", text: ["partyline"].concat(b.mcp || []).join(", ") }),
      el("td", { class: "n", text: String((b.sessions || []).length) }),
      el("td", {}, PL.tag(st.text, st.kind), b.why ? el("div", { class: "sub", text: b.why }) : null));
  }

  function outsideRow(s) {
    return el("tr", {}, el("td", { class: "n", text: s.ref || s.tab }),
      el("td", {}, el("div", { text: s.title }), el("div", { class: "sub phone-only mono", text: [s.engine, s.model].filter(Boolean).join(" · ") })),
      el("td", { class: "eng", text: s.engine }), el("td", { class: "mdl mono dim", text: s.model || "-" }),
      el("td", { class: "where mono", text: BV.tilde(s.folder, BP.home) }),
      el("td", {}, s.note ? PL.status(s.note, s.note.includes("restart") ? "warn" : "ok") : el("span", { class: "dim", text: "-" })));
  }

  async function drawList(byTimer) {
    const data = await PL.get("/api/boundaries", byTimer);
    BP.home = data.home;
    BP.header("Partyline · Data boundaries", "Boundaries", BV.meta(data));
    PL.notice(data.problem || "", "fail");
    const tools = document.getElementById("nav-tools");
    const add = el("a", { class: "button primary", href: BV.href("new"), text: "+ New boundary" });
    tools.replaceChildren(add);
    const restart = data.boundaries.filter((b) => b.status === "needs restart" || b.status === "unknown").length;
    const blocked = data.boundaries.filter((b) => b.status === "blocked").length;
    document.getElementById("list-tag").replaceChildren(...[restart ? PL.tag(restart + (restart === 1 ? " needs a restart" : " need a restart"), "warn") : null,
      blocked ? PL.tag(blocked + " blocked", "fail") : null].filter(Boolean));
    document.getElementById("list-rows").replaceChildren(...data.boundaries.map(listRow));
    const empty = document.getElementById("list-empty");
    empty.hidden = data.boundaries.length > 0;
    empty.replaceChildren(PL.empty("No boundaries", "Create one with + New boundary, or `ptln boundary add <dir>`."));
    document.getElementById("outside-rows").replaceChildren(...data.outside.map(outsideRow));
    document.getElementById("outside-count").textContent = String(data.outside.length);
    const oe = document.getElementById("outside-empty");
    oe.hidden = data.outside.length > 0;
    oe.replaceChildren(PL.empty("None", "Every running session is in a boundary, or none is running."));
    document.getElementById("off-list").replaceChildren(...data.off.map((o) => el("li", { title: o.text }, el("span", { text: o.name }), el("span", { class: "dim", text: o.name.startsWith("Loops") ? "not started" : "off" }))));
    document.getElementById("limits-list").replaceChildren(...data.limits.map((t) => el("li", { text: t })));
  }

  async function boot() {
    PL.nav("/boundaries");
    const r = BV.route(location.search);
    const note = BP.takeLater();
    document.getElementById("view-" + r.view).hidden = false;
    try {
      if (r.view === "list") {
        await drawList(false);
        setInterval(() => { if (!document.querySelector("dialog")) drawList(true).catch(() => {}); }, 20000);
      } else if (r.view === "form") await BP.form(r.b);
      else await BP.detail(r.b, note);
    } catch (err) {
      PL.notice("Could not read the boundaries: " + err.message, "fail");
    }
    if (note.note) PL.toast(note.note);
  }
  document.addEventListener("DOMContentLoaded", boot);
}
