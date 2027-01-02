// One waiting loop's screen on the Loops board: the same words as the approval popup, from
// /api/loops/waiting, with a button per choice. It is built with the el it is given (PL.el on the
// page, a fixture under Node), and every value goes on the page as text. A browser signed in to
// view only gets the buttons disabled with how to sign in to decide; the server refuses it anyway.
(function (root) {
  "use strict";

  const WEB = ["approve", "dismiss", "fix", "stop", "reverse"];
  const POPUP_ONLY = "Reject with a note in the popup: ctrl-\\ then a";

  function capital(s) { return s ? s[0].toUpperCase() + s.slice(1) : ""; }
  function parsed(text) { try { return JSON.parse(text); } catch (_) { return {}; } }

  // choices is WHAT TO DO, then the footer's keys that decide something (stop, reverse).
  function choices(item) {
    return [...(item.choices || []), ...(item.footer || []).filter((c) => c.action)];
  }

  // card builds item's screen. opts: { decide, note, actions, pick(item, choice) }.
  function card(item, opts, el) {
    const can = (c) => (opts.actions || WEB).includes(c.action);
    const stopped = item.status === "stopped";
    const nodes = [
      el("div", { class: "approval-status" },
        el("span", { class: "status " + (stopped ? "fail" : "accent"), text: "● " + item.status + (item.position && !stopped ? " · " + item.position : "") }),
        el("span", { class: "dim", text: item.where || "" })),
      el("h3", { text: item.heading || "" }),
    ];
    for (const s of item.sections || []) {
      nodes.push(el("section", { class: "approval-section" }, el("h4", { text: s.title }),
        ...(s.lines || []).map((l) => el("div", { class: "approval-line" + (l.warn ? " warn" : "") },
          el("span", { class: "approval-label", text: l.label || "" }),
          l.code ? el("code", { text: l.text }) : el("span", { text: l.text })))));
    }
    const rows = choices(item).map((c) => {
      const off = !opts.decide ? (opts.note || "") : !can(c) ? POPUP_ONLY : "";
      const b = el("button", { type: "button", class: "button" + (c.action === "stop" ? " danger" : ""), disabled: !!off, text: capital(c.label) });
      if (!off) b.addEventListener("click", () => opts.pick(item, c));
      return el("li", { class: "approval-choice" + (c.suggested ? " suggested" : "") }, b,
        el("div", {}, c.line ? el("p", { text: c.line }) : null,
          c.suggested ? el("span", { class: "tag ok", text: c.suggested }) : null,
          off && opts.decide ? el("p", { class: "approval-off", text: off }) : null));
    });
    if (rows.length) {
      nodes.push(el("section", { class: "approval-section" }, el("h4", { text: "What to do" }),
        opts.decide ? null : el("p", { class: "approval-off", text: opts.note || "" }),
        el("ul", { class: "approval-choices" }, ...rows)));
    }
    return el("div", { class: "decide approval" }, ...nodes);
  }

  // decide makes one choice: the server issues a code for it, the person types it back, and the
  // server checks it and decides. pl is PL (post, codeConfirm, notice); it resolves when done.
  async function decide(item, c, pl) {
    const ask = { loop: item.run, choice: c.action, finding: item.finding || "", revision: item.revision || 0 };
    const res = await pl.post("/api/loops/code", ask);
    if (!res.ok) return pl.notice(res.text || "No code was issued; nothing was decided.", "fail");
    const issued = parsed(res.text);
    const typed = await pl.codeConfirm({ title: capital(issued.label || c.label), code: issued.code,
      body: "Type this code to confirm. It works once, for " + Math.round((issued.seconds || 120) / 60) + " minutes, for this choice only.",
      ok: capital(c.label), danger: c.action === "stop" });
    if (!typed) return pl.notice("Nothing was decided.", "");
    const done = await pl.post("/api/loops/decide", { loop: ask.loop, choice: ask.choice, finding: ask.finding, code: typed });
    if (!done.ok) return pl.notice(done.text || "Nothing was decided.", "fail");
    pl.notice(capital(parsed(done.text).done || "decided") + ".", "ok");
  }

  const api = { card: card, choices: choices, decide: decide, WEB: WEB };
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.partylineApproval = api;
})(typeof globalThis !== "undefined" ? globalThis : this);
