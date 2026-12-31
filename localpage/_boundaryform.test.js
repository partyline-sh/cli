"use strict";
const { test } = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const BV = require("./boundariesview.js");

async function form(boundary, options = {}) {
  class Node {
    constructor(tag) { this.tag = tag; this.children = []; this.events = {}; this.classList = { add() {} }; this.value = ""; this.hidden = false; this.attrs = {}; this.textContent = ""; }
    append(...xs) { this.children.push(...xs); }
    replaceChildren(...xs) { this.children = xs; }
    setAttribute(k, v) { this.attrs[k] = v; if (k === "value") this.value = v; if (k === "disabled") this.disabled = true; if (k === "hidden") this.hidden = true; }
    getAttribute(k) { return this.attrs[k] ?? null; }
    addEventListener(k, fn) { (this.events[k] ||= []).push(fn); }
    focus() { document.activeElement = this; }
    querySelector(tag) { return this.children.flatMap((c) => typeof c === "object" ? [c, c.querySelector(tag)] : []).find((c) => c && c.tag === tag) || null; }
    async fire(event, key = "Enter") { for (const fn of this.events[event] || []) await fn({ key, preventDefault() {} }); await settle(); }
  }
  const nodes = new Map();
  const get = (id) => { if (!nodes.has(id)) nodes.set(id, new Node("div")); return nodes.get(id); };
  const limitsTag = fs.readFileSync(require.resolve("./boundaries.html"), "utf8").match(/<[^>]+id="f-limits"[^>]*>/)[0];
  get("f-limits").hidden = /\bhidden\b/.test(limitsTag);
  const folderWrap = new Node("div");
  get("f-folder").parentElement = folderWrap;
  const document = { createElement: (tag) => new Node(tag), getElementById: get, querySelector: () => options.complete ? folderWrap.children.find((c) => c.className === "dropdown" && !c.hidden) || null : null };
  const timers = new Map(); let timerId = 0;
  const context = vm.createContext({ document, setTimeout: (fn) => { timers.set(++timerId, fn); return timerId; }, clearTimeout(id) { timers.delete(id); }, window: {}, location: { reload() {} }, console });
  vm.runInContext(fs.readFileSync(require.resolve("./ui.js"), "utf8"), context);
  const PL = context.PL;
  const requests = [], notices = [];
  const engines = ["claude", "codex", "other"];
  const originalGet = async (url) => url.includes("/models?") ? { listed: [url.includes("claude") ? "acme/one" : "acme/two"] } : url.includes("/mcp") ? { offers: [{ name: "db" }] } : { boundary, named: true, empty_rule: boundary?.models.length === 0 ? "models" : "", home: "/home", defaults: { engines_mode: "any", models_mode: "any", mcp_mode: "list" }, engines, unavailable_engines: { other: "Cannot enforce MCP" } };
  PL.get = async (url) => options.get ? options.get(url, originalGet) : originalGet(url);
  PL.confirm = options.confirm || (async () => true);
  PL.notice = (msg) => { notices.push(msg); };
  const BP = { header() {}, folderInput(input, pick) { if (options.complete) PL.complete(input, async () => [{ value: "~/notes/" }], pick); }, hiddenOK: async () => true, go() {}, send: async (url, body) => {
    requests.push({ url, body: JSON.parse(JSON.stringify(body)) });
    if (options.send) { const result = await options.send(url, body); if (result) return result; }
    if (url.endsWith("/picker") && options.picker) return options.picker(body);
    if (url.endsWith("/picker")) return { ok: true, data: { name: (body.rules.folders?.[0] || "").split("/").at(-1), valid: !!body.candidate && !/[ *]/.test(body.candidate), value: body.candidate + (body.prefix ? "*" : ""), defaults: body.rules.models_mode === "any" ? ["acme/one", "acme/two"] : body.rules.models.filter((m) => !m.includes("*")) } };
    return { ok: true, data: url.endsWith("/plan") ? { plans: [{ folder: "/work", id: "plan-1", steps: [] }] } : { uncovered: [] } };
  } };
  context.window = { partylineBoundaries: BP, partylineBoundariesView: BV };
  vm.runInContext(fs.readFileSync(require.resolve("./boundaryform.js"), "utf8"), context);
  await BP.form(boundary ? "test" : "");
  await settle();
  return { get, requests, notices, background: () => { const callbacks = [...timers.values()]; timers.clear(); return Promise.all(callbacks.map((fn) => fn())); } };
}
async function settle() { for (let i = 0; i < 12; i++) await Promise.resolve(); }
function text(node) { return typeof node === "string" ? node : (node.textContent || "") + node.children.map(text).join(" "); }

test("create collapsed defaults, unavailable engine reason, model checkboxes and default choices", async () => {
  const { get, requests, notices } = await form();
  assert.equal(get("f-limits").hidden, true);
  assert.match(get("f-summary").textContent, /^Any engine · any model · MCP: none besides Partyline/);
  await get("f-limits-edit").fire("click");
  assert.equal(get("f-limits").hidden, false);
  const disabled = get("f-engines").children[2];
  assert.equal(disabled.querySelector("input").disabled, true);
  assert.match(text(disabled), /Cannot enforce MCP/);
  assert.equal(get("f-models-any").querySelector("input").checked, true);
  const any = get("f-models-any").querySelector("input"); any.checked = false; await any.fire("change");
  assert.equal(get("f-model-picker").hidden, false);
  assert.match(text(get("f-listed")), /claude.*acme\/one.*codex.*acme\/two/);
  assert.equal(get("f-default").children[0].textContent, "Require a model at launch");
  await get("f-save").fire("click");
  assert.equal(requests.some((r) => r.url.endsWith("/create")), false);
  assert.match(notices.at(-1), /Choose at least one/);
  const model = get("f-listed").children[0].children[1].querySelector("input");
  model.checked = true; await model.fire("change");
  await get("f-save").fire("click");
  const saved = requests.find((r) => r.url.endsWith("/create")).body;
  assert.equal(saved.engines_mode, "any"); assert.deepEqual(saved.engines, []);
  assert.equal(saved.models_mode, "list"); assert.deepEqual(saved.models, ["acme/one"]);
  assert.equal(saved.mcp_mode, "list"); assert.deepEqual(saved.mcp, []);
  assert.deepEqual(saved.plans, { "/work": "plan-1" });
});

test("default create body, MCP warning and allow-all mode", async () => {
  const { get, requests } = await form();
  assert.equal(get("f-default").children[0].textContent, "Engine's own default");
  assert.deepEqual(get("f-default").children.map((o) => o.value), ["", "acme/one", "acme/two"]);
  await get("f-save").fire("click");
  let saved = requests.filter((r) => r.url.endsWith("/create")).at(-1).body;
  assert.equal(saved.models_mode, "any"); assert.deepEqual(saved.models, []);
  get("f-mcp-mode").value = "list"; await get("f-mcp-mode").fire("change");
  assert.match(get("f-mcp-warning").textContent, /withheld from sessions outside/);
  assert.equal(get("f-mcp").hidden, false);
  await get("f-mcp-all").fire("click");
  await get("f-save").fire("click");
  saved = requests.filter((r) => r.url.endsWith("/create")).at(-1).body;
  assert.equal(saved.mcp_mode, "any"); assert.deepEqual(saved.mcp, []);
});

test("unrelated edit preserves legacy ANY and unexpressible patterns literally", async () => {
  for (const models of [["any"], ["ANY"], ["*/secure", "provider/*-large", "acme/one"]]) {
    const { get, requests } = await form({ name: "test", engines: ["claude"], models, mcp: [], default_model: "" });
    get("f-name").value = "renamed"; await get("f-name").fire("input");
    await get("f-save").fire("click");
    const saved = requests.find((r) => r.url.endsWith("/edit")).body;
    assert.equal(saved.models_mode, "list"); assert.deepEqual(saved.models, models);
    if (models.length > 1) assert.match(text(get("f-models")), /Preserved rule: \*\/secure/);
  }
});

test("legacy unavailable engine survives unrelated saves and can be removed", async () => {
  const { get, requests } = await form({ name: "test", engines: ["claude", "other"], models: ["acme/one"], mcp: [] });
  assert.match(text(get("f-listed")), /other.*acme\/two/);
  assert.deepEqual(requests.filter((r) => r.url.endsWith("/picker")).at(-1).body.engines, ["claude", "other"]);
  get("f-name").value = "renamed"; await get("f-name").fire("input");
  await get("f-save").fire("click");
  assert.deepEqual(requests.filter((r) => r.url.endsWith("/edit")).at(-1).body.engines, ["claude", "other"]);
  const any = get("f-engines-any").querySelector("input");
  any.checked = true; await any.fire("change");
  any.checked = false; await any.fire("change");
  const legacy = get("f-engines").children[2];
  assert.equal(legacy.querySelector("input").disabled, true);
  const remove = legacy.querySelector("button");
  assert.equal(remove.getAttribute("aria-label"), "Remove legacy engine: other");
  await remove.fire("click");
  await get("f-save").fire("click");
  assert.deepEqual(requests.filter((r) => r.url.endsWith("/edit")).at(-1).body.engines, ["claude"]);
  assert.equal(get("f-engines").children[2].querySelector("input").disabled, true);
  assert.equal(get("f-engines").children[2].querySelector("input").checked, false);
  assert.equal(get("f-engines").children[2].querySelector("button"), null);
  assert.doesNotMatch(text(get("f-listed")), /other/);
});

test("adding a duplicate model clears and disables the add control", async () => {
  const { get, requests } = await form({ name: "test", engines: ["claude"], models: ["acme/one"], mcp: [] });
  get("f-pattern").value = "acme/one";
  await get("f-pattern").fire("input");
  assert.equal(get("f-model-add").disabled, false);
  await get("f-model-add").fire("click");
  assert.equal(get("f-pattern").value, "");
  assert.equal(get("f-model-add").disabled, true);
  await get("f-pattern").fire("keydown");
  await get("f-save").fire("click");
  assert.deepEqual(requests.find((r) => r.url.endsWith("/edit")).body.models, ["acme/one"]);
});

test("failed folder-name replacement keeps the displayed folder and Create in sync", async () => {
  const offers = [];
  let reject;
  const pending = new Promise((resolve, fail) => { reject = fail; });
  const { get, requests, notices } = await form(undefined, {
    picker: (body) => {
      if (body.rules.folders?.[0] === "~/second") return pending;
      return { ok: true, data: { name: "first", defaults: [] } };
    },
    get: (url, normal) => { if (url.includes("/mcp?")) offers.push(url); return normal(url); },
  });
  get("f-folder").value = "~/first"; await get("f-folder").fire("change");
  assert.equal(get("f-name").value, "first");
  get("f-folder").value = "~/second"; await get("f-folder").fire("change");
  assert.match(text(get("f-folders")), /~\/second/);
  assert.doesNotMatch(text(get("f-folders")), /~\/first/);
  assert.equal(get("f-name").value, "");
  assert.equal(offers.at(-1), "/api/boundaries/mcp?folder=~%2Fsecond");
  reject(new Error("Name lookup offline")); await settle();
  assert.match(notices.at(-1), /Could not suggest.*Name lookup offline/);
  get("f-name").value = "Manual"; await get("f-name").fire("input");
  await get("f-save").fire("click");
  const saved = requests.find((r) => r.url.endsWith("/create")).body;
  assert.deepEqual(saved.folders, ["~/second"]);
  assert.equal(saved.name, "Manual");
});

test("live model validation, prefix option and blocked repair confirmation path", async () => {
  const { get, requests } = await form({ name: "blocked", engines: ["claude"], models: [], mcp: [] });
  assert.equal(get("f-blocked").hidden, false);
  assert.match(text(get("f-blocked")), /empty models rule/);
  await get("f-blocked").children[1].fire("click");
  assert.deepEqual(requests.find((r) => r.url.endsWith("/repair")).body, { b: "test", rule: "models" });
  get("f-pattern").value = "bad * syntax"; await get("f-pattern").fire("input");
  assert.equal(get("f-model-add").disabled, true);
  get("f-pattern").value = "acme/"; await get("f-pattern").fire("input");
  const prefix = get("f-prefix").querySelector("input"); prefix.checked = true; await prefix.fire("change");
  await get("f-model-add").fire("click");
  await get("f-save").fire("click");
  assert.deepEqual(requests.find((r) => r.url.endsWith("/edit")).body.models, ["acme/*"]);
});


test("folder selection prefills the shared suggested name", async () => {
  const { get, requests } = await form();
  get("f-folder").value = "~/work/ledger/";
  await get("f-folder").fire("change");
  assert.equal(get("f-name").value, "ledger");
  await get("f-save").fire("click");
  const saved = requests.find((r) => r.url.endsWith("/create")).body;
  assert.deepEqual(saved.folders, ["~/work/ledger"]);
  assert.equal(saved.name, "ledger");
});

test("failed picker refresh preserves saved default through rename", async () => {
  const { get, requests } = await form({ name: "test", engines: ["claude"], models: ["acme/*"], mcp: [], default_model: "acme/custom" }, { picker: () => ({ ok: false, data: {}, error: "Refused" }) });
  assert.equal(get("f-default").value, "acme/custom");
  assert.ok(get("f-default").children.some((o) => o.value === "acme/custom"));
  get("f-name").value = "renamed"; await get("f-name").fire("input");
  await get("f-save").fire("click");
  assert.equal(requests.find((r) => r.url.endsWith("/edit")).body.default_model, "acme/custom");
});

test("folder suggestions follow changes until name is manually edited", async () => {
  const { get } = await form();
  for (const name of ["ledger", "notes"]) {
    get("f-folder").value = "~/" + name; await get("f-folder").fire("change");
    assert.equal(get("f-name").value, name);
  }
  get("f-name").value = "Mine"; await get("f-name").fire("input");
  get("f-folder").value = "~/other"; await get("f-folder").fire("change");
  assert.equal(get("f-name").value, "Mine");
});

test("engine restriction starts with capable engines and refuses an empty list", async () => {
  const { get, requests, notices } = await form();
  const any = get("f-engines-any").querySelector("input"); any.checked = false; await any.fire("change");
  assert.equal(get("f-engines").children[0].querySelector("input").checked, true);
  for (const i of [0, 1]) { const box = get("f-engines").children[i].querySelector("input"); box.checked = false; await box.fire("change"); }
  await get("f-save").fire("click");
  assert.equal(requests.some((r) => r.url.endsWith("/create")), false);
  assert.ok(notices.length);
});

test("pattern-covered catalog models are checked with the covering rule", async () => {
  const { get } = await form({ name: "test", engines: ["claude"], models: ["acme/*"], mcp: [] }, { picker: () => ({ ok: true, data: { defaults: ["acme/one"], covered: { "acme/one": "acme/*" } } }) });
  const row = get("f-listed").children[0].children[1];
  assert.equal(row.querySelector("input").checked, true);
  assert.equal(row.querySelector("input").disabled, true);
  assert.match(text(row), /Allowed by acme\/\*/);
});

test("catalog loading and failure are distinct and failures can be retried", async () => {
  let resolve, calls = 0;
  const pending = new Promise((r) => { resolve = r; });
  const { get } = await form(undefined, { get: async (url, normal) => {
    if (!url.includes("engine=claude")) return normal(url);
    if (++calls === 1) { await pending; throw new Error("offline"); }
    return { listed: ["acme/retried"] };
  } });
  assert.match(text(get("f-listed")), /Reading models/);
  resolve(); await settle();
  const retry = get("f-listed").children[0].children.at(-1);
  assert.match(text(retry), /Retry/);
  await retry.fire("click");
  assert.match(text(get("f-listed")), /acme\/retried/);
});

test("picker requests omit catalogs and unrelated redraws do not refresh", async () => {
  const { get, requests } = await form();
  const before = requests.filter((r) => r.url.endsWith("/picker")).length;
  get("f-mcp-mode").value = "list"; await get("f-mcp-mode").fire("change");
  assert.equal(requests.filter((r) => r.url.endsWith("/picker")).length, before);
  for (const { body } of requests.filter((r) => r.url.endsWith("/picker"))) {
    assert.equal("listed" in body, false);
    assert.deepEqual(body.engines, ["claude", "codex"]);
  }
});

test("successful picker reconciles defaults only when the rules exclude them", async () => {
  let exclude = false;
  const { get, requests } = await form({ name: "test", engines: ["claude"], models: ["*/secure"], mcp: [], default_model: "custom/secure" }, { picker: () => ({ ok: true, data: { defaults: exclude ? ["acme/one"] : ["custom/secure", "acme/one"] } }) });
  assert.deepEqual(get("f-default").children.map((o) => o.value), ["", "custom/secure", "acme/one"]);
  assert.equal(get("f-default").value, "custom/secure");
  exclude = true;
  get("f-pattern").value = "candidate"; await get("f-pattern").fire("input");
  assert.equal(get("f-default").value, "");
  await get("f-save").fire("click");
  assert.equal(requests.find((r) => r.url.endsWith("/edit")).body.default_model, "");
});


test("removing an exact model keeps a default allowed by the remaining pattern", async () => {
  const { get, requests } = await form({ name: "test", engines: ["claude"], models: ["acme/one", "acme/*"], mcp: [], default_model: "acme/one" }, { picker: () => ({ ok: true, data: { defaults: ["acme/one"], covered: { "acme/one": "acme/*" } } }) });
  await get("f-models").children[0].fire("click");
  assert.equal(get("f-default").value, "acme/one");
  await get("f-save").fire("click");
  const saved = requests.find((r) => r.url.endsWith("/edit")).body;
  assert.deepEqual(saved.models, ["acme/*"]);
  assert.equal(saved.default_model, "acme/one");
});

test("a delayed folder name cannot erase replacement input or overwrite a newer selection", async () => {
  let resolve;
  const pending = new Promise((r) => { resolve = r; });
  const { get, requests } = await form(undefined, { picker: (body) => body.rules.folders?.[0] === "~/first" ? pending : ({ ok: true, data: { name: "second", defaults: ["acme/one"] } }) });
  get("f-folder").value = "~/first";
  const first = get("f-folder").fire("change"); await settle();
  assert.equal(get("f-folder").value, "");
  get("f-folder").value = "~/second"; await get("f-folder").fire("input");
  resolve({ ok: true, data: { name: "first" } }); await first;
  assert.equal(get("f-folder").value, "~/second");
  assert.equal(get("f-name").value, "");
  await get("f-folder").fire("change");
  assert.equal(get("f-name").value, "second");
  await get("f-save").fire("click");
  assert.deepEqual(requests.find((r) => r.url.endsWith("/create")).body.folders, ["~/second"]);
});

test("prototype-named catalog ids can be selected without a covering rule", async () => {
  const { get, requests } = await form(undefined, { get: (url, normal) => url.includes("/models?") ? { listed: ["constructor", "toString", "__proto__"] } : normal(url) });
  const any = get("f-models-any").querySelector("input"); any.checked = false; await any.fire("change");
  for (const row of get("f-listed").children[0].children.slice(1)) {
    const input = row.querySelector("input");
    assert.equal(input.checked, false); assert.equal(!!input.disabled, false);
  }
  const input = get("f-listed").children[0].children[1].querySelector("input"); input.checked = true; await input.fire("change");
  await get("f-save").fire("click");
  assert.deepEqual(requests.find((r) => r.url.endsWith("/create")).body.models, ["constructor"]);
});

test("empty successful catalog responses offer an explicit cache-refresh retry", async () => {
  const urls = [];
  const { get } = await form(undefined, { get: (url, normal) => {
    if (!url.includes("engine=claude")) return normal(url);
    urls.push(url); return { listed: url.includes("retry=1") ? ["acme/retried"] : [] };
  } });
  const retry = get("f-listed").children[0].children.at(-1).children[0];
  assert.match(text(retry), /No models listed. Retry/);
  await retry.fire("click");
  assert.match(urls.at(-1), /retry=1/);
  assert.match(text(get("f-listed")), /acme\/retried/);
  assert.ok(get("f-default").children.length > 0);
});

test("Create reports a form change during planning without submitting an old plan", async () => {
  let resolve;
  const pending = new Promise((r) => { resolve = r; });
  const { get, requests, notices } = await form(undefined, { send: (url) => url.endsWith("/plan") ? pending : undefined });
  const saving = get("f-save").fire("click"); await settle();
  get("f-name").value = "Changed"; await get("f-name").fire("input");
  resolve({ ok: true, data: { plans: [] } }); await saving;
  assert.match(notices.at(-1), /form changed.*Press Create again/);
  assert.equal(requests.some((r) => r.url.endsWith("/create")), false);
});


test("actual folder completion accepts a suggestion click and keeps Tab available for deeper paths", async () => {
  const { get, requests } = await form(undefined, { complete: true });
  const input = get("f-folder"); input.focus(); input.value = "~/no"; await input.fire("input");
  const dropdown = input.parentElement.children[0];
  assert.equal(dropdown.hidden, false);
  await input.fire("keydown", "Tab");
  assert.equal(input.value, "~/notes/");
  assert.equal(get("f-folders").children.length, 0);
  await dropdown.children[0].fire("mousedown");
  assert.equal(get("f-name").value, "notes");
  assert.match(text(get("f-folders")), /~\/notes/);
  assert.equal(input.value, "");
  await get("f-save").fire("click");
  assert.deepEqual(requests.find((r) => r.url.endsWith("/create")).body.folders, ["~/notes"]);
});


test("adding a model during delayed Create planning rejects the stale snapshot without a folder", async () => {
  let resolve;
  const pending = new Promise((r) => { resolve = r; });
  const { get, requests, notices } = await form(undefined, { send: (url) => url.endsWith("/plan") ? pending : undefined });
  const any = get("f-models-any").querySelector("input"); any.checked = false; await any.fire("change");
  get("f-pattern").value = "one"; await get("f-pattern").fire("input"); await get("f-model-add").fire("click");
  const saving = get("f-save").fire("click"); await settle();
  get("f-pattern").value = "two"; await get("f-pattern").fire("input"); await get("f-model-add").fire("click");
  resolve({ ok: true, data: { plans: [] } }); await saving;
  assert.deepEqual(requests.find((r) => r.url.endsWith("/plan")).body.models, ["one"]);
  assert.match(notices.at(-1), /form changed/);
  assert.equal(requests.some((r) => r.url.endsWith("/create")), false);
});

test("stale background planning is silent", async () => {
  let resolve;
  const pending = new Promise((r) => { resolve = r; });
  const { get, notices, background } = await form(undefined, { send: (url) => url.endsWith("/plan") ? pending : undefined });
  const planning = background(); await settle();
  get("f-name").value = "Changed"; await get("f-name").fire("input");
  resolve({ ok: true, data: { plans: [] } }); await planning;
  assert.deepEqual(notices, []);
});

test("MCP selections survive temporarily choosing None besides Partyline", async () => {
  const { get, requests } = await form({ name: "test", engines: ["claude"], models: ["acme/one"], mcp: ["db"] });
  get("f-mcp-mode").value = "none"; await get("f-mcp-mode").fire("change");
  await get("f-save").fire("click");
  assert.deepEqual(requests.filter((r) => r.url.endsWith("/edit")).at(-1).body.mcp, []);
  get("f-mcp-mode").value = "list"; await get("f-mcp-mode").fire("change");
  assert.equal(get("f-mcp").children[1].querySelector("button").getAttribute("aria-checked"), "true");
  await get("f-save").fire("click");
  assert.deepEqual(requests.filter((r) => r.url.endsWith("/edit")).at(-1).body.mcp, ["db"]);
});

test("obsolete MCP successes and failures cannot replace the selected folder offers", async () => {
  for (const fails of [false, true]) {
    let resolve, reject;
    const pending = new Promise((res, rej) => { resolve = res; reject = rej; });
    const { get } = await form(undefined, { get: (url, normal) => url === "/api/boundaries/mcp" ? pending : url.includes("/mcp?") ? { offers: [{ name: "folder-db" }] } : normal(url) });
    get("f-folder").value = "~/notes"; await get("f-folder").fire("change");
    assert.match(text(get("f-mcp")), /folder-db/);
    if (fails) reject(new Error("offline")); else resolve({ offers: [{ name: "home-db" }] });
    await settle();
    assert.match(text(get("f-mcp")), /folder-db/);
    assert.doesNotMatch(text(get("f-mcp")), /home-db/);
  }
});

test("rejected picker requests explain failure, retain default and allow retry", async () => {
  let offline = true;
  const { get } = await form({ name: "test", engines: ["claude"], models: ["acme/*"], mcp: [], default_model: "acme/custom" }, { picker: (body) => {
    if (offline) throw new Error("Network unavailable");
    return { ok: true, data: { valid: true, value: body.candidate, defaults: ["acme/custom"] } };
  } });
  assert.match(get("f-model-error").textContent, /Network unavailable/);
  assert.equal(get("f-model-add").disabled, true);
  assert.equal(get("f-default").value, "acme/custom");
  offline = false; get("f-pattern").value = "retry"; await get("f-pattern").fire("input");
  assert.equal(get("f-model-add").disabled, false);
  assert.equal(get("f-model-error").textContent, "");
  assert.equal(get("f-default").value, "acme/custom");
});


test("Create submits the planned snapshot even if controls change during confirmation", async () => {
  let resolve;
  const pending = new Promise((r) => { resolve = r; });
  const { get, requests } = await form(undefined, {
    confirm: () => pending,
    send: (url) => url.endsWith("/plan") ? { ok: true, data: { plans: [] } } : undefined,
  });
  const any = get("f-models-any").querySelector("input"); any.checked = false; await any.fire("change");
  get("f-pattern").value = "one"; await get("f-pattern").fire("input"); await get("f-model-add").fire("click");
  const saving = get("f-save").fire("click"); await settle();
  get("f-pattern").value = "two"; await get("f-pattern").fire("input"); await get("f-model-add").fire("click");
  resolve(true); await saving;
  const planned = requests.find((r) => r.url.endsWith("/plan")).body;
  const created = requests.find((r) => r.url.endsWith("/create")).body;
  assert.deepEqual(created, { ...planned, plans: {} });
  assert.deepEqual(created.models, ["one"]);
});
