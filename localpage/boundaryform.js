// The Boundaries page's form: a new boundary (name, folders, engines, models, the model a session
// starts on, MCP servers), or a boundary's rules. Create shows what each folder's joining restarts
// and closes before anything is written; Save goes back to the boundary's page and shows what
// restarts to apply the new rules there.
"use strict";
{
  const { el } = PL;
  const BP = window.partylineBoundaries;
  const BV = window.partylineBoundariesView;
  const byId = (id) => document.getElementById(id);

  BP.form = async function (key) {
    const editing = !!key;
    const f = { name: "", orig: "", folders: [], engines: [], models: [], def: "", mcp: [], was: [], listed: {}, offers: [], plans: null };
    let engines = [];
    if (editing) {
      const one = await PL.get("/api/boundaries/one?b=" + encodeURIComponent(key));
      const b = one.boundary;
      BP.home = one.home;
      engines = one.engines;
      Object.assign(f, { name: one.named ? b.name : "", orig: one.named ? b.name : "", engines: b.engines.slice(), models: b.models.slice(), def: b.default_model || "", mcp: b.mcp.slice(), was: b.mcp.slice() });
      BP.header("Boundaries › " + b.name + " › Rules", b.name, "Nothing changes until you press Save.");
      for (const n of byId("f-folders-field").children) n.hidden = true;
      byId("f-folders-field").append(el("span", { class: "help", text: "Folders are added and taken out on the boundary's page." }));
      byId("f-save").textContent = "Save rules";
      byId("f-plan-title").textContent = "What Save will do";
      byId("f-plan").replaceChildren(el("p", { class: "dim", text: "Saves the rules. A session in it that started under other rules then needs a restart: what restarts and closes is shown on the boundary's page before anything restarts." }));
    } else {
      const list = await PL.get("/api/boundaries");
      BP.home = list.home;
      engines = list.engines;
      BP.header("Boundaries › New", "New boundary", "Nothing changes until you press Create.");
    }
    if (editing) byId("f-name").value = f.name;
    else f.name = byId("f-name").value; // typed while the page was still reading
    byId("f-name").addEventListener("input", () => { f.name = byId("f-name").value; replan(); });
    byId("f-cancel").addEventListener("click", () => { location.href = editing ? BV.href("detail", key) : BV.href("list"); });

    const folderInput = byId("f-folder");
    const addFolder = async (v) => {
      let p = v.trim();
      while (p.length > 1 && p.endsWith("/")) p = p.slice(0, -1);
      if (!await BP.hiddenOK(p)) return;
      if (p && !f.folders.includes(p)) f.folders.push(p);
      folderInput.value = "";
      draw();
      readMCP();
      replan();
    };
    if (!editing) {
      BP.folderInput(folderInput, () => {});
      folderInput.addEventListener("keydown", (e) => { if (e.key === "Enter" && folderInput.value.trim() && !document.querySelector(".dropdown:not([hidden])")) addFolder(folderInput.value); });
      folderInput.addEventListener("change", () => { if (folderInput.value.trim()) addFolder(folderInput.value); });
    }
    byId("f-pattern").addEventListener("keydown", (e) => {
      if (e.key !== "Enter") return;
      const p = byId("f-pattern").value.trim();
      if (p && !f.models.includes(p)) f.models.push(p);
      byId("f-pattern").value = "";
      draw();
      replan();
    });
    byId("f-default").addEventListener("change", () => { f.def = byId("f-default").value; replan(); });

    async function listModels(engine) {
      if (f.listed[engine]) return;
      f.listed[engine] = [];
      try { f.listed[engine] = (await PL.get("/api/boundaries/models?engine=" + encodeURIComponent(engine))).listed; } catch (err) { f.listed[engine] = []; }
      draw();
    }
    async function readMCP() {
      const q = editing ? "b=" + encodeURIComponent(key) : f.folders.length ? "folder=" + encodeURIComponent(f.folders[0]) : "";
      try { f.offers = (await PL.get("/api/boundaries/mcp" + (q ? "?" + q : ""))).offers; } catch (err) { f.offers = []; }
      draw();
    }

    function draw() {
      PL.pills(byId("f-folders"), f.folders.map((p) => ({ value: p, label: p })), f.folders, null, { mono: true, remove: (v) => { f.folders = f.folders.filter((x) => x !== v); draw(); readMCP(); replan(); } });
      PL.pills(byId("f-engines"), engines.map((e) => ({ value: e, label: e })), f.engines, (v) => {
        f.engines = BV.toggle(f.engines, v);
        if (f.engines.includes(v)) listModels(v);
        draw();
        replan();
      });
      PL.pills(byId("f-models"), f.models.map((m) => ({ value: m, label: m })), f.models, null, { mono: true, remove: (v) => {
        f.models = f.models.filter((x) => x !== v);
        if (f.def === v) f.def = "";
        draw();
        replan();
      } });
      const listed = [];
      for (const e of f.engines) for (const m of f.listed[e] || []) if (!listed.includes(m) && !f.models.includes(m)) listed.push(m);
      PL.pills(byId("f-listed"), listed.slice(0, 40).map((m) => ({ value: m, label: m })), [], (v) => { f.models.push(v); draw(); replan(); }, { mono: true });
      const sel = byId("f-default");
      const opts = BV.defaults(f.models);
      if (f.def && !opts.includes(f.def)) opts.push(f.def); // saved before, matched by a pattern: kept
      sel.replaceChildren(...opts.map((m) => el("option", { value: m, text: m || "none: a session names its model" })));
      sel.value = f.def;
      const names = f.offers.map((o) => o.name);
      for (const n of f.mcp.concat(f.was)) if (!names.includes(n)) names.push(n);
      const from = (n) => (f.offers.find((o) => o.name === n) || {}).from || "";
      byId("f-mcp").replaceChildren(PL.switchRow("partyline", "Partyline's own · always on", true, null, true),
        ...names.map((n) => PL.switchRow(n, [from(n), f.was.includes(n) && !f.mcp.includes(n) ? "was on" : ""].filter(Boolean).join(" · "), f.mcp.includes(n),
          (on) => { f.mcp = on ? f.mcp.concat([n]) : f.mcp.filter((x) => x !== n); draw(); replan(); })));
    }

    const body = () => ({ b: key || "", name: f.name.trim(), engines: f.engines, models: f.models, default_model: f.def, mcp: f.mcp, folders: editing ? [] : f.folders });
    let timer = 0;
    function replan() {
      if (editing) return;
      clearTimeout(timer);
      timer = setTimeout(plan, 300);
    }
    async function plan() {
      const r = await BP.send("/api/boundaries/create/plan", body());
      if (!r.ok) {
        f.plans = null;
        byId("f-plan").replaceChildren(el("p", { class: "dim", text: f.name.trim() ? r.error : "Give it a name to see what Create will do." }));
        byId("f-same").textContent = "";
        return;
      }
      showPlans(r.data);
    }
    function showPlans(data) {
      f.plans = data.plans;
      BP.offShort = data.off_short || BP.offShort;
      const box = [];
      if (!data.plans.length) box.push(el("p", { class: "dim", text: "Adds the boundary with no folder yet: it covers nothing until a folder joins it." }));
      for (const p of data.plans) {
        box.push(el("h3", { class: "mono", text: BV.tilde(p.folder, BP.home) }));
        if (p.refused) box.push(el("p", { class: "refused", text: "Not possible: " + p.refused + "." }));
        else if (p.steps.length) box.push(BP.stepList(p, "In this folder", "Elsewhere"));
        else box.push(el("p", { class: "dim", text: "No session runs in it: nothing restarts or closes." }));
      }
      if (data.plans.length) box.push(el("p", { class: "dim", text: "Off in these folders from now on: " + data.off_short + "." }));
      byId("f-plan").replaceChildren(...box);
      byId("f-same").textContent = data.same ? "Same as " + data.same : "";
    }

    byId("f-save").addEventListener("click", async () => {
      if (editing) return save();
      await plan();
      if (!f.plans) return;
      const what = f.plans.map((p) => BV.tilde(p.folder, BP.home) + ": " + BV.counts(p)).join("; ");
      if (!await PL.confirm({ title: "Create " + f.name.trim() + "?", body: what ? "Then adds " + what + "." : "It has no folder yet.", ok: "Create boundary" })) return;
      const plans = {};
      for (const p of f.plans) plans[p.folder] = p.id;
      const r = await BP.send("/api/boundaries/create", Object.assign(body(), { plans: plans }));
      if (r.data.changed && r.data.plans) { PL.notice(r.error, ""); showPlans({ plans: r.data.plans, off_short: BP.offShort }); return; }
      if (!r.ok) { PL.notice(r.error, "fail"); return; }
      BP.go("detail", r.data.b, { note: r.data.note, pending: r.data.pending ? r.data.pending.folder : "", pendingNote: r.data.pending ? r.data.pending.error : "" });
    });

    async function save() {
      const rename = f.name.trim() !== f.orig;
      if (rename && !f.name.trim() && !await PL.confirm({ title: "Remove the name " + f.orig + "?", body: "The boundary keeps its folders and rules, and is then shown by its first folder's name.", ok: "Remove the name" })) return;
      const r = await BP.send("/api/boundaries/edit", Object.assign(body(), { rename: rename }));
      if (!r.ok) { PL.notice(r.error, "fail"); return; }
      let note = r.data.note;
      if (r.data.uncovered.length) note += " Not kept from the boundaries until restarted: " + r.data.uncovered.join("; ") + ".";
      BP.go("detail", r.data.b || key, { note: note, restart: !!r.data.restart });
    }

    for (const e of f.engines) listModels(e);
    draw();
    readMCP();
    replan();
  };
}
