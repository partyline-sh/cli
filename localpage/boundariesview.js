// What the Boundaries page draws, worked out without a page: the words and colours of a status, a
// session's state and its rules, a plan's steps in order, the header's figures, and where the
// address points. boundaries.js puts it on the page; _boundariesview.test.js tests it under Node.
(function (root) {
  "use strict";

  // tilde shows a path under the home folder as ~/….
  function tilde(path, home) {
    if (!path) return "";
    if (home && (path === home || path.startsWith(home + "/"))) return "~" + path.slice(home.length);
    return path;
  }

  // status is a boundary's status as its tag says it, as the menu's row says it.
  function status(b) {
    switch (b.status) {
      case "ok": return { text: "ok", kind: "ok" };
      case "needs restart": return { text: "needs restart · " + b.to_restart, kind: "warn" };
      case "unknown": return { text: "unknown · restart to check", kind: "warn" };
    }
    return { text: b.status || "", kind: "fail" };
  }

  // state is a session's state in words (as `ptln boundary show` says it), with its colour.
  function state(s) {
    switch (s) {
      case "waiting": return { text: "needs you", kind: "accent" };
      case "active": return { text: "working", kind: "work" };
      case "": case undefined: return { text: "-", kind: "neutral" };
    }
    return { text: s, kind: "neutral" };
  }

  // rules is a session's rules in its boundary: current, restart to apply, not known, or on a model
  // the boundary does not allow.
  function rules(s) {
    if (s.outside) return { text: "outside its boundary", kind: "fail" };
    switch (s.rules) {
      case "current": return { text: "current", kind: "ok" };
      case "restart to apply": return { text: "restart to apply", kind: "warn" };
    }
    return { text: s.rules || "not known", kind: "neutral" };
  }

  // steps is a plan's steps in the order the menu lists them: those in the folder (or the
  // boundary) first, then those elsewhere, each group under its heading.
  function steps(plan, here, elsewhere) {
    const groups = [];
    for (const where of ["folder", "elsewhere"]) {
      const list = (plan.steps || []).filter((s) => s.where === where);
      if (list.length) groups.push({ heading: where === "folder" ? here : elsewhere, steps: list });
    }
    return groups;
  }

  // counts says in a few words what a plan does: "restarts 2 · closes 1 · leaves 1".
  function counts(plan) {
    const n = { restart: 0, close: 0, leave: 0 };
    for (const s of plan.steps || []) n[s.action] = (n[s.action] || 0) + 1;
    const out = [];
    if (plan.folder) out.push("adds the folder");
    if (n.restart) out.push("restarts " + n.restart);
    if (n.close) out.push("closes " + n.close);
    if (n.leave) out.push("leaves " + n.leave);
    return out.join(" · ") || "nothing to do";
  }

  // acts says whether a plan does anything that can be confirmed.
  function acts(plan) { return !plan.refused && ((plan.steps || []).some((s) => s.action !== "leave") || !!plan.folder); }

  // meta is the list's header line.
  function meta(data) {
    const bs = data.boundaries || [];
    const folders = bs.reduce((n, b) => n + (b.folders || []).length, 0);
    const inside = bs.reduce((n, b) => n + (b.sessions || []).length, 0);
    // A session elsewhere can need a restart for several boundaries: it is one restart.
    const panes = new Set();
    for (const b of bs) {
      for (const s of b.sessions || []) if (s.rules !== "current" && !s.outside) panes.add(s.pane);
      for (const s of b.restart_elsewhere || []) panes.add(s.pane);
    }
    const waiting = panes.size;
    const parts = [plural(bs.length, "boundary", "boundaries"), plural(folders, "folder", "folders"), plural(inside, "session inside", "sessions inside")];
    if (waiting) parts.push(plural(waiting, "restart waiting", "restarts waiting"));
    return parts.join(" · ");
  }

  function plural(n, one, many) { return n + " " + (n === 1 ? one : many); }

  // route is where the address points: the list, a new boundary, a boundary, or its rules.
  function route(search) {
    const q = new URLSearchParams(search || "");
    if (q.has("new")) return { view: "form", b: "" };
    if (q.get("edit")) return { view: "form", b: q.get("edit") };
    if (q.get("b")) return { view: "detail", b: q.get("b") };
    return { view: "list", b: "" };
  }

  // href is the address of a view.
  function href(view, b) {
    if (view === "new") return "/boundaries?new";
    if (view === "edit") return "/boundaries?edit=" + encodeURIComponent(b);
    if (view === "detail") return "/boundaries?b=" + encodeURIComponent(b);
    return "/boundaries";
  }

  // defaults is what Starts on can be: none, or a model ticked with no * in it.
  function defaults(models) { return [""].concat((models || []).filter((m) => !m.includes("*"))); }

  // toggle adds value to list, or takes it out.
  function toggle(list, value) { return list.includes(value) ? list.filter((v) => v !== value) : list.concat([value]); }

  // errorText is a refusal's words: the JSON body's error, else the text as it came.
  function errorText(text) {
    try {
      const v = JSON.parse(text);
      if (v && typeof v.error === "string") return v.error;
    } catch (err) { /* not JSON: a refusal by the page server itself */ }
    return text || "refused";
  }

  // allowedText is what a boundary allows, as the refused banner says it.
  function allowedText(engines, models) {
    const list = (xs) => (xs && xs.length ? xs.join(", ") : "none");
    return list(engines) + " on " + list(models);
  }

  // hidden says whether a typed folder has a part starting with a dot (~/.ssh, ~/work/.cache).
  function hidden(path) { return String(path || "").trim().split("/").some((part) => part.startsWith(".") && part !== "." && part !== ".."); }

  function ruleSummary(b) {
    return {
      engines: b.engines_mode === "any" ? "any engine (boundary-capable only)" : b.engines.join(", ") || "none",
      models: b.models_mode === "any" ? "any model" : b.models.join(", ") || "none",
      starts: b.default_model || (b.models_mode === "any" ? "engine's own default" : "Require a model at launch"),
      mcp: b.mcp_mode === "any" ? "not limited" : "partyline (always)" + (b.mcp.length ? ", " + b.mcp.join(", ") : "")
    };
  }

  const api = { ruleSummary, hidden, tilde, status, state, rules, steps, counts, acts, meta, route, href, defaults, toggle, errorText, allowedText };
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.partylineBoundariesView = api;
})(typeof globalThis !== "undefined" ? globalThis : this);
