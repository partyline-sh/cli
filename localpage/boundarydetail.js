// One boundary on the Boundaries page: its sessions (engine, model, state, whether they run under
// its rules now), restart to apply, moving a session in, starting a new one, its rules and
// folders, the sessions elsewhere that can still read it, and removing it. Every change shows its
// plan and asks first (boundaries.js, BP.planFlow).
"use strict";
{
  const { el } = PL;
  const BP = window.partylineBoundaries;
  const BV = window.partylineBoundariesView;
  const byId = (id) => document.getElementById(id);

  BP.detail = async function (key, carried) {
    let data = null, picked = "", engine = "";
    const tilde = (p) => BV.tilde(p, BP.home);

    async function load(byTimer) {
      data = await PL.get("/api/boundaries/one?b=" + encodeURIComponent(key), byTimer);
      BP.home = data.home;
      BP.offShort = data.off_short;
      key = data.boundary.key;
      draw();
    }
    const reload = () => load(false).catch((err) => PL.notice("Could not read the boundary: " + err.message, "fail"));

    function draw() {
      const b = data.boundary;
      BP.header("Boundaries › " + b.name, b.name, [b.folders.map(tilde).join(", ") || "no folder yet", b.engines.join(", ") || "no engine", b.models.join(", ") || "no model"].join(" · "));
      const edit = el("a", { class: "button", href: BV.href("edit", key), text: "Edit rules" });
      const st = BV.status(b);
      byId("header-tools").replaceChildren(el("span", { class: "local-badge", text: "⌂ on this Mac only" }), edit);
      byId("d-status").replaceChildren(PL.tag(st.text, st.kind), b.why ? el("span", { class: "dim", text: b.why }) : "");
      byId("d-edit").href = BV.href("edit", key);
      byId("d-sessions-title").textContent = "Sessions in " + b.name;
      const restart = byId("d-restart");
      restart.hidden = !b.to_restart;
      restart.textContent = "Restart " + b.to_restart + " to apply";
      byId("d-rows").replaceChildren(...b.sessions.map(sessionRow));
      byId("d-empty").hidden = b.sessions.length > 0;
      byId("d-empty").replaceChildren(PL.empty("No session in it", "Move one in below, or start one here."));
      drawMove(b);
      drawStart(b);
      drawRules(b);
      byId("d-elsewhere-panel").hidden = !b.restart_elsewhere.length;
      byId("d-elsewhere").replaceChildren(...b.restart_elsewhere.map((s) => el("li", {}, el("span", { text: (s.ref || s.tab) + " · " + s.title + " " }), el("span", { class: "mono dim", text: s.engine }))),
        el("li", {}, el("span", { class: "dim", text: "Restart to apply restarts them too." }), button("Restart", "small", restartAll)));
      byId("d-remove-title").textContent = "Remove " + b.name;
      byId("d-remove-text").textContent = "Takes out its " + b.folders.length + " " + (b.folders.length === 1 ? "folder" : "folders") + " and markers. What is left running with nothing restricting it is shown before anything is removed.";
      byId("d-remove").textContent = "Remove " + b.name + "…";
    }

    function button(label, cls, run) {
      const b = el("button", { type: "button", class: "button " + (cls || ""), text: label });
      b.addEventListener("click", run);
      return b;
    }

    function sessionRow(s) {
      const stt = BV.state(s.state), rl = BV.rules(s);
      const acts = el("td", { class: "act" });
      if (s.rules !== "current" && !s.outside) acts.append(button("Restart", "small", () => restartOne(s)));
      acts.append(button("Remove…", "small ghost", () => removeSession(s)));
      return el("tr", {}, el("td", { class: "n", text: s.ref || s.tab }),
        el("td", {}, el("div", { text: s.title }), el("div", { class: "sub mono", text: tilde(s.folder) }),
          el("div", { class: "sub phone-only mono", text: [s.engine, s.model].filter(Boolean).join(" · ") }),
          el("div", { class: "phone-only row-state" }, PL.status(stt.text, stt.kind), " ", PL.tag(rl.text, rl.kind))),
        el("td", { class: "eng", text: s.engine }), el("td", { class: "mdl mono dim", text: s.model || "-" }),
        el("td", { class: "stt" }, stt.text === "-" ? el("span", { class: "dim", text: "-" }) : PL.status(stt.text, stt.kind)), el("td", { class: "rl" }, PL.tag(rl.text, rl.kind)), acts);
    }

    function restartAll() {
      byId("d-restart-plan").scrollIntoView({ block: "nearest" });
      BP.planFlow({ box: byId("d-restart-plan"), planUrl: "/api/boundaries/restart/plan", doUrl: "/api/boundaries/restart", body: { b: key },
        here: "In " + data.boundary.name, elsewhere: "Elsewhere, so they can no longer read its folders", actions: [{ label: "Restart", primary: true }], after: reload });
    }
    byId("d-restart").addEventListener("click", restartAll);

    function restartOne(s) {
      BP.planFlow({ box: byId("d-restart-plan"), planUrl: "/api/boundaries/restart-one/plan", doUrl: "/api/boundaries/restart-one", body: { b: key, session: s.pane },
        actions: [{ label: "Restart " + (s.ref || s.tab), primary: true }], after: reload });
    }

    async function removeSession(s) {
      const r = await BP.send("/api/boundaries/close/plan", { b: key, session: s.pane });
      if (!r.ok) { PL.notice(r.error, "fail"); return; }
      const d = r.data, frees = d.frees.filter((t) => t !== (s.ref || s.tab));
      const body = d.why + ", so it cannot leave on its own. Close it: " + d.plan.steps[0].why + ". Or take " + tilde(d.folder) + " out of " + data.boundary.name +
        (frees.length ? ", which also frees tab " + frees.join(", ") : "") + ".";
      const pick = await PL.choose({ title: d.head, body: body, choices: [{ value: "close", label: "Close tab " + (s.ref || s.tab), danger: true }, { value: "folder", label: "Take folder out…" }] });
      if (pick === "close") {
        const done = await BP.send("/api/boundaries/close", { b: key, session: s.pane, plan: d.plan.id });
        if (!done.ok) PL.notice(done.error, "fail");
        else PL.toast(done.data.note);
        reload();
      } else if (pick === "folder") folderOut(d.folder);
    }

    async function folderOut(folder) {
      const done = await BP.removal("/api/boundaries/folder/remove/plan", "/api/boundaries/folder/remove", { b: key, folder: folder }, "Take it out");
      if (!done) return;
      if (data.boundary.folders.length === 1) BP.go("list", "", { note: done.note });
      else { PL.toast(done.note); reload(); }
    }

    function drawMove(b) {
      byId("d-move-sub").textContent = "Its folder joins " + b.name + ". Sessions are restarted on the same conversation and model, never switched.";
      const box = byId("d-cands");
      if (!data.candidates.length) { box.replaceChildren(PL.empty("No session outside a boundary", "Sessions in no boundary show here.")); return; }
      box.replaceChildren(...data.candidates.map((c) => {
        const s = c.session;
        const input = el("input", { type: "radio", name: "cand", value: s.pane, checked: picked === s.pane });
        input.addEventListener("change", () => { picked = s.pane; planMove(s); });
        return el("label", { class: "choice" + (c.allowed ? "" : " off") }, input,
          el("div", {}, el("div", { text: (s.ref || s.tab) + " · " + s.title }), el("div", { class: "sub", text: [s.engine, s.model, tilde(s.folder)].filter(Boolean).join(" · ") })),
          PL.tag(c.allowed ? "can run here" : c.why, c.allowed ? "ok" : "fail"));
      }));
    }

    function planMove(s) {
      BP.planFlow({ box: byId("d-move-plan"), planUrl: "/api/boundaries/move/plan", doUrl: "/api/boundaries/move", body: { b: key, session: s.pane },
        here: "In the folder that joins", elsewhere: "Elsewhere, so they can no longer read this folder",
        actions: [{ label: "Move and restart", primary: true }, { label: "Move, restart the others later", later: true }],
        cancel: () => { picked = ""; drawMove(data.boundary); }, after: () => { picked = ""; reload(); } });
    }

    function drawStart(b) {
      const folder = byId("s-folder"), keep = folder.value;
      folder.replaceChildren(...b.folders.map((p) => el("option", { value: p, text: tilde(p) })));
      if (b.folders.includes(keep)) folder.value = keep;
      if (!b.engines.includes(engine)) engine = b.engines[0] || "";
      PL.segmented(byId("s-engine"), b.engines.map((e) => ({ value: e, label: e })), engine, (v) => { engine = v; drawStart(data.boundary); readModels(); });
      byId("s-go").disabled = !b.folders.length || !engine;
      byId("s-help").textContent = !b.folders.length ? "It has no folder yet: add one under Rules." : "Only models " + b.name + " allows are listed.";
    }

    let modelsFor = "";
    async function readModels() {
      const sel = byId("s-model");
      if (!engine) { sel.replaceChildren(); return; }
      if (modelsFor === engine && sel.options.length) return;
      modelsFor = engine;
      try {
        const got = await PL.get("/api/boundaries/models?b=" + encodeURIComponent(key) + "&engine=" + encodeURIComponent(engine));
        sel.replaceChildren(...got.offers.map((m) => el("option", { value: m, text: m })));
        byId("s-go").disabled = !got.offers.length;
        if (!got.offers.length) byId("s-help").textContent = "Nothing to offer: " + data.boundary.name + " lists only patterns, and " + engine + " lists no model here that one matches.";
      } catch (err) { PL.notice(err.message, "fail"); }
    }

    byId("s-go").addEventListener("click", async () => {
      const r = await BP.send("/api/boundaries/start", { b: key, folder: byId("s-folder").value, engine: engine, model: byId("s-model").value || "" });
      if (r.ok) { PL.toast(r.data.note); setTimeout(reload, 1500); return; }
      if (r.data.refused) refusedBanner(r.data.refused);
      else PL.notice(r.error, "fail");
    });

    // refusedBanner says a launch was refused, with the ways out the menu offers: start what it
    // allows instead, or edit its rules.
    function refusedBanner(x) {
      const box = byId("banner");
      box.className = "banner fail";
      const instead = x.instead ? button("Start with " + x.instead + " instead", "small", () => { engine = x.instead; drawStart(data.boundary); readModels(); box.hidden = true; byId("s-engine").scrollIntoView({ block: "nearest" }); }) : null;
      const edit = el("a", { class: "button small ghost", href: BV.href("edit", x.b), text: "Edit rules" });
      box.replaceChildren(el("div", {}, el("strong", { text: "Launch refused. " }), x.rule + ", so nothing was started. Allowed here: " + BV.allowedText(x.engines, x.models) + "."),
        el("div", { class: "actions" }, instead, edit, button("Dismiss", "small ghost", () => { box.hidden = true; })));
      box.hidden = false;
      box.scrollIntoView({ block: "nearest" });
    }

    function drawRules(b) {
      const folders = el("div", { class: "folder-list" }, ...b.folders.map((p) => el("div", {}, el("span", { class: "mono", text: tilde(p) + " " }),
        (b.missing_folders || []).includes(p) ? PL.tag("no longer there", "warn") : null, button("take out", "small ghost", () => folderOut(p)))));
      const add = el("button", { type: "button", class: "link", text: "+ add" });
      add.addEventListener("click", () => { byId("d-add").hidden = false; byId("d-folder").focus(); });
      folders.append(add);
      byId("d-rules").replaceChildren(PL.kv([["Engines", b.engines.join(", ") || "none"], ["Models", el("span", { class: "mono", text: b.models.join(", ") || "none" })],
        ["Starts on", el("span", { class: "mono", text: b.default_model || "none: a session names its model" })],
        ["MCP", el("span", {}, "partyline ", el("span", { class: "dim", text: "(always)" }), b.mcp.length ? ", " + b.mcp.join(", ") : "")], ["Folders", folders]]));
    }

    BP.folderInput(byId("d-folder"), () => {});
    const planFolder = (folder) => BP.planFlow({ box: byId("d-folder-plan"), planUrl: "/api/boundaries/folder/plan", doUrl: "/api/boundaries/folder/add", body: { b: key, folder: folder },
      here: "In this folder", elsewhere: "Elsewhere, so they can no longer read this folder", actions: [{ label: "Add and restart", primary: true }],
      after: (res) => { byId("d-folder").value = ""; byId("d-add").hidden = true; reload(); } });
    byId("d-folder-go").addEventListener("click", async () => { if (await BP.hiddenOK(byId("d-folder").value)) planFolder(byId("d-folder").value); });

    byId("d-remove").addEventListener("click", async () => {
      const done = await BP.removal("/api/boundaries/remove/plan", "/api/boundaries/remove", { b: key }, "Remove");
      if (done) BP.go("list", "", { note: done.note });
    });

    await load(false);
    readModels();
    if (carried.pending) {
      byId("d-add").hidden = false;
      byId("d-folder").value = tilde(carried.pending);
      if (carried.pendingNote) PL.notice(carried.pendingNote, "");
      planFolder(carried.pending);
    }
    if (carried.restart) restartAll();
    setInterval(() => {
      if (document.querySelector("dialog, .decide") || document.activeElement && /INPUT|SELECT/.test(document.activeElement.tagName)) return;
      load(true).catch(() => {});
    }, 20000);
  };
}
