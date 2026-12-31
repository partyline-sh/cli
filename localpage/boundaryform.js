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
    const f = { engines_mode: "", models_mode: "", mcp_mode: "", name: "", orig: "", folders: [], engines: [], models: [], def: "", mcp: [], was: [], listed: {}, offers: [], plans: null };
    let engines = [];
    let nameEdited = editing, pickerInputs = "";
    const catalogs = {}, covered = Object.create(null);
    let mcpChoice = "none", prefix = false, pickerSeq = 0, mcpSeq = 0, modelValue = "";
    PL.collapse(byId("f-limits-edit"), byId("f-limits"));
    let unavailable = {};
    if (editing) {
      const one = await PL.get("/api/boundaries/one?b=" + encodeURIComponent(key));
      const b = one.boundary;
      BP.home = one.home;
      engines = one.engines;
      unavailable = one.unavailable_engines || {};
      Object.assign(f, { engines_mode: b.engines_mode || "list", models_mode: b.models_mode || "list", mcp_mode: b.mcp_mode || "list", name: one.named ? b.name : "", orig: one.named ? b.name : "", engines: b.engines.slice(), models: b.models.slice(), def: b.default_model || "", mcp: b.mcp.slice(), was: b.mcp.slice() });
      mcpChoice = f.mcp_mode === "any" ? "any" : f.mcp.length ? "list" : "none";
      if (one.empty_rule) {
        const fix = el("button", { class: "button small", type: "button", text: "Allow any " + one.empty_rule });
        const banner = byId("f-blocked");
        banner.hidden = false;
        banner.className = "banner";
        banner.append(el("span", { text: "Blocked by an empty " + one.empty_rule + " rule." }), fix);
        fix.addEventListener("click", async () => {
          if (!await PL.confirm({ title: "Repair empty " + one.empty_rule + " rule?", body: "Allows any " + one.empty_rule + ". Unsaved changes will be discarded.", ok: "Apply fix" })) return;
          const r = await BP.send("/api/boundaries/repair", { b: key, rule: one.empty_rule });
          if (!r.ok) return PL.notice(r.error, "fail");
          location.reload();
        });
      }
      BP.header("Boundaries › " + b.name + " › Rules", b.name, "Nothing changes until you press Save.");
      for (const n of byId("f-folders-field").children) n.hidden = true;
      byId("f-folders-field").append(el("span", { class: "help", text: "Folders are added and taken out on the boundary's page." }));
      byId("f-save").textContent = "Save rules";
      byId("f-plan-title").textContent = "What Save will do";
      byId("f-plan").replaceChildren(el("p", { class: "dim", text: "Saves the rules. A session in it that started under other rules then needs a restart: what restarts and closes is shown on the boundary's page before anything restarts." }));
    } else {
      const list = await PL.get("/api/boundaries");
      Object.assign(f, list.defaults);
      BP.home = list.home;
      engines = list.engines;
      unavailable = list.unavailable_engines || {};
      BP.header("Boundaries › New", "New boundary", "Nothing changes until you press Create.");
    }
    if (editing) byId("f-name").value = f.name;
    else { f.name = byId("f-name").value; nameEdited = !!f.name; } // typed while the page was still reading
    byId("f-name").addEventListener("input", () => { nameEdited = true; f.name = byId("f-name").value; replan(); });
    byId("f-cancel").addEventListener("click", () => { location.href = editing ? BV.href("detail", key) : BV.href("list"); });

    const folderInput = byId("f-folder");
    let folderRevision = 0;
    folderInput.addEventListener("input", () => { ++folderRevision; });
    const addFolder = async (v) => {
      const revision = ++folderRevision;
      let p = v.trim();
      while (p.length > 1 && p.endsWith("/")) p = p.slice(0, -1);
      if (!await BP.hiddenOK(p) || revision !== folderRevision) return;
      folderInput.value = "";
      if (p) f.folders = [p];
      if (p && !nameEdited) {
        f.name = "";
        byId("f-name").value = "";
      }
      draw();
      readMCP();
      replan();
      if (p && !nameEdited) {
        let named;
        try { named = await BP.send("/api/boundaries/picker", { rules: body(), engines: [], candidate: "", prefix: false }); }
        catch (err) { named = { ok: false, error: err.message }; }
        if (revision !== folderRevision || f.folders[0] !== p || nameEdited) return;
        if (!named.ok) {
          PL.notice("Could not suggest a folder name. Enter a name to continue. " + (named.error || "Try again."), "fail");
          return;
        }
        f.name = named.data.name;
        byId("f-name").value = f.name;
      }
      draw();
      replan();
    };
    if (!editing) {
      BP.folderInput(folderInput, (v, method) => { if (method !== "tab") addFolder(v); });
      folderInput.addEventListener("keydown", (e) => { if (e.key === "Enter" && folderInput.value.trim() && !document.querySelector(".dropdown:not([hidden])")) addFolder(folderInput.value); });
      folderInput.addEventListener("change", () => { if (folderInput.value.trim()) addFolder(folderInput.value); });
    }
    byId("f-engines-any").append(PL.checkbox("Any engine", f.engines_mode === "any", (on) => {
      if (!on && !f.engines.length) f.engines = allowedEngines();
      f.engines_mode = on ? "any" : "list"; changed();
    }));
    byId("f-models-any").append(PL.checkbox("Any model", f.models_mode === "any", (on) => {
      f.models_mode = on ? "any" : "list"; changed();
    }));
    byId("f-prefix").append(PL.checkbox("ids starting with…", false, (on) => { prefix = on; refreshPicker(); }));
    byId("f-pattern").addEventListener("input", refreshPicker);
    function addModel() {
      if (!modelValue || byId("f-model-add").disabled) return;
      if (!f.models.includes(modelValue)) f.models.push(modelValue);
      byId("f-pattern").value = "";
      modelValue = "";
      byId("f-model-add").disabled = true;
      ++pickerSeq; // Ignore any validation still in flight for the cleared input.
      changed();
    }
    byId("f-model-add").addEventListener("click", addModel);
    byId("f-pattern").addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); addModel(); } });
    byId("f-mcp-mode").addEventListener("change", () => {
      mcpChoice = byId("f-mcp-mode").value;
      f.mcp_mode = mcpChoice === "any" ? "any" : "list";
      changed();
    });
    byId("f-mcp-all").addEventListener("click", async () => {
      if (!await PL.confirm({ title: "Allow all MCP servers?", body: "Servers can send this folder's text out. Servers claimed by other boundaries stay withheld.", ok: "Allow all" })) return;
      mcpChoice = "any"; f.mcp_mode = "any"; changed();
    });
    function changed() { draw(); replan(); }
    async function refreshPicker() {
      const seq = ++pickerSeq;
      byId("f-model-add").disabled = true;
      const rules = { engines_mode: f.engines_mode, engines: f.engines, models_mode: f.models_mode, models: f.models, default_model: f.def };
      let r;
      try { r = await BP.send("/api/boundaries/picker", { rules, engines: allowedEngines(), candidate: byId("f-pattern").value, prefix }); }
      catch (err) { r = { ok: false, error: err.message || "Could not validate the model. Try again." }; }
      if (seq !== pickerSeq) return;
      const valid = r.ok && r.data.valid;
      modelValue = valid ? r.data.value : "";
      byId("f-model-add").disabled = !valid;
      const invalid = !!byId("f-pattern").value && !valid;
      byId("f-pattern").setAttribute("aria-invalid", String(invalid));
      byId("f-model-error").textContent = !r.ok ? r.error : invalid ? "Enter a model id, without spaces or wildcard characters." : "";
      if (!r.ok) return; // A failed refresh cannot invalidate a saved default.
      Object.keys(covered).forEach((m) => delete covered[m]);
      Object.assign(covered, r.data.covered || {});
      const sel = byId("f-default");
      const opts = ["", ...new Set((r.data.defaults || []).filter(Boolean))];
      sel.replaceChildren(...opts.map((m) => el("option", { value: m, text: m || (f.models_mode === "any" ? "Engine's own default" : "Require a model at launch") })));
      if (f.def && !opts.includes(f.def)) { f.def = ""; replan(); }
      sel.value = f.def;
      draw();
    }
    function allowedEngines() { return f.engines_mode === "any" ? engines.filter((e) => !unavailable[e]) : f.engines; }
    byId("f-default").addEventListener("change", () => { f.def = byId("f-default").value; changed(); });

    async function listModels(engine, retry = false) {
      if (catalogs[engine]) return;
      catalogs[engine] = "loading";
      try {
        f.listed[engine] = (await PL.get("/api/boundaries/models?engine=" + encodeURIComponent(engine) + (retry ? "&retry=1" : ""))).listed;
        catalogs[engine] = "ready";
        pickerInputs = ""; // The refreshed catalog also changes the default-model choices.
      } catch (err) { catalogs[engine] = "failed"; }
      draw();
    }

    function retryModels(engine, empty = false) {
      const button = el("button", { type: "button", text: empty ? "No models listed. Retry" : "Could not read models. Retry" });
      button.addEventListener("click", () => { delete catalogs[engine]; listModels(engine, true); draw(); });
      return button;
    }
    async function readMCP() {
      const seq = ++mcpSeq;
      const q = editing ? "b=" + encodeURIComponent(key) : f.folders.length ? "folder=" + encodeURIComponent(f.folders[0]) : "";
      let offers;
      try { offers = (await PL.get("/api/boundaries/mcp" + (q ? "?" + q : ""))).offers; } catch (err) { offers = []; }
      if (seq !== mcpSeq) return;
      f.offers = offers;
      draw();
    }

    function draw() {
      const restoreFocus = PL.keepFocus(byId("f-limits"));
      PL.pills(byId("f-folders"), f.folders.map((p) => ({ value: p, label: p })), f.folders, null, { mono: true, remove: (v) => { f.folders = f.folders.filter((x) => x !== v); draw(); readMCP(); replan(); } });
      byId("f-summary").textContent = (f.engines_mode === "any" ? "Any engine" : f.engines.join(", ") || "No engines") + " · " + (f.models_mode === "any" ? "any model" : f.models.length + " model rules") + " · MCP: " + (mcpChoice === "any" ? "not limited" : mcpChoice === "none" ? "none besides Partyline" : "only these") + " (servers can send this folder's text out)";
      byId("f-engines-any").querySelector("input").checked = f.engines_mode === "any";
      byId("f-models-any").querySelector("input").checked = f.models_mode === "any";
      byId("f-engines").replaceChildren(...engines.map((e) => {
        const checkbox = PL.checkbox(e, f.engines_mode === "any" ? !unavailable[e] : f.engines.includes(e), () => {
          if (f.engines_mode === "any") f.engines = allowedEngines();
          f.engines_mode = "list"; f.engines = BV.toggle(f.engines, e); changed();
        }, unavailable[e], "engine:" + e);
        if (!unavailable[e] || f.engines_mode === "any" || !f.engines.includes(e)) return checkbox;
        const remove = el("div");
        PL.pills(remove, [{ value: e, label: "legacy engine: " + e }], f.engines, null, { remove: (v) => {
          f.engines = f.engines.filter((x) => x !== v); changed();
        } });
        return el("div", { class: "control-stack" }, checkbox, remove);
      }));
      byId("f-model-picker").hidden = f.models_mode === "any";
      PL.pills(byId("f-models"), f.models.map((m) => ({ value: m, label: !m.includes("*") ? m : (m.length > 1 && m.indexOf("*") === m.length - 1) ? "ids starting with " + m.slice(0, -1) : "Preserved rule: " + m })), f.models, null, { mono: true, remove: (v) => {
        f.models = f.models.filter((x) => x !== v);
        changed();
      } });
      byId("f-listed").replaceChildren(...allowedEngines().map((e) => {
        listModels(e);
        return el("fieldset", {}, el("legend", { text: e }), ...(f.listed[e] || []).map((m) => PL.checkbox(m, f.models.includes(m) || !!covered[m], () => { f.models = BV.toggle(f.models, m); changed(); }, covered[m] ? "Allowed by " + covered[m] + ". Remove that rule above to remove access." : "", e + ":" + m)),
          catalogs[e] === "failed" ? retryModels(e) : catalogs[e] === "loading" ? el("span", { class: "help", text: "Reading models…" }) : !f.listed[e].length ? el("span", {}, retryModels(e, true), el("span", { class: "help", text: "You can also add a model id below." })) : null);
      }));
      byId("f-mcp-mode").value = mcpChoice;
      byId("f-mcp").hidden = mcpChoice !== "list";
      byId("f-mcp-warning").textContent = mcpChoice === "list" ? "A chosen server is also withheld from sessions outside this boundary. Servers can send this folder's text out." : mcpChoice === "any" ? "Servers can send this folder's text out. Servers claimed by other boundaries stay withheld." : "Only Partyline's own server loads.";
      const inputs = JSON.stringify([f.engines_mode, f.engines, f.models_mode, f.models, f.def]);
      if (inputs !== pickerInputs) { pickerInputs = inputs; refreshPicker(); }
      const names = f.offers.map((o) => o.name).filter((n) => n !== "partyline");
      for (const n of f.mcp.concat(f.was)) if (!names.includes(n)) names.push(n);
      const from = (n) => (f.offers.find((o) => o.name === n) || {}).from || "";
      byId("f-mcp").replaceChildren(PL.switchRow("partyline", "Partyline's own · always on", true, null, true),
        ...names.map((n) => PL.switchRow(n, [from(n), f.was.includes(n) && !f.mcp.includes(n) ? "was on" : ""].filter(Boolean).join(" · "), f.mcp.includes(n),
          (on) => { f.mcp_mode = "list"; f.mcp = on ? f.mcp.concat([n]) : f.mcp.filter((x) => x !== n); draw(); replan(); })));
      restoreFocus();
    }

    const body = () => ({ b: key || "", name: f.name.trim(), engines_mode: f.engines_mode, models_mode: f.models_mode, mcp_mode: f.mcp_mode, engines: f.engines_mode === "any" ? [] : f.engines, models: f.models_mode === "any" ? [] : f.models, default_model: f.def, mcp: f.mcp_mode === "any" || mcpChoice === "none" ? [] : f.mcp, folders: editing ? [] : f.folders });
    let timer = 0;
    function replan() {
      if (editing) return;
      clearTimeout(timer);
      timer = setTimeout(plan, 300);
    }
    async function plan(fromSave = false) {
      const request = JSON.parse(JSON.stringify(body()));
      const r = await BP.send("/api/boundaries/create/plan", request);
      if (JSON.stringify(request) !== JSON.stringify(body())) {
        if (fromSave) PL.notice("The form changed while preparing Create. Press Create again to review the updated plan.", "");
        return false;
      }
      if (!r.ok) {
        f.plans = null;
        byId("f-plan").replaceChildren(el("p", { class: "dim", text: f.name.trim() ? r.error : "Give it a name to see what Create will do." }));
        byId("f-same").textContent = "";
        return false;
      }
      showPlans(r.data);
      return { request, plans: r.data.plans.slice() };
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
      if (f.engines_mode === "list" && !f.engines.length || f.models_mode === "list" && !f.models.length) {
        PL.notice("Choose at least one engine and model, or allow any.", "fail");
        return;
      }
      if (editing) return save();
      clearTimeout(timer);
      const planned = await plan(true);
      if (!planned) return;
      const { request, plans: confirmedPlans } = planned;
      const what = confirmedPlans.map((p) => BV.tilde(p.folder, BP.home) + ": " + BV.counts(p)).join("; ");
      if (!await PL.confirm({ title: "Create " + f.name.trim() + "?", body: what ? "Then adds " + what + "." : "It has no folder yet.", ok: "Create boundary" })) return;
      const plans = {};
      for (const p of confirmedPlans) plans[p.folder] = p.id;
      const r = await BP.send("/api/boundaries/create", Object.assign(request, { plans: plans }));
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


    byId("f-default").replaceChildren(el("option", { value: "", text: f.models_mode === "any" ? "Engine's own default" : "Require a model at launch" }), ...(f.def ? [el("option", { value: f.def, text: f.def })] : []));
    byId("f-default").value = f.def;
    draw();
    readMCP();
    replan();
  };
}
