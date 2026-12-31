// Off-screen fixture screenshots with installed Chrome and Node's built-in CDP client.
// Run: node localpage/_boundaryform.browser.cjs <output-directory>
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const { spawn } = require('node:child_process');
const assert = require('node:assert/strict');

(async () => {
  const output = path.resolve(process.argv[2]);
  fs.mkdirSync(output, { recursive: true });
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'boundary-browser-'));
  let chrome, ws;
  const engines = ['claude', 'codex', 'opencode', 'gemini'];
  const defaults = { engines_mode: 'any', models_mode: 'any', mcp_mode: 'list' };
  const boundary = { name: 'Private notes', engines: ['claude'], models: ['*/secure', 'acme/secure-large'], mcp: ['database'], default_model: 'acme/secure-large' };
  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url, 'http://localhost');
    if (url.pathname.startsWith('/api/')) {
      let raw = ''; for await (const part of req) raw += part;
      const ask = raw ? JSON.parse(raw) : {};
      let data = {};
      if (url.pathname === '/api/session') data = { token: 'fixture' };
      if (url.pathname === '/api/boundaries') data = { home: '/home', engines, defaults, unavailable_engines: { gemini: 'Partyline cannot restrict its MCP servers' } };
      if (url.pathname.endsWith('/one')) data = { home: '/home', engines, named: true, boundary: url.searchParams.get('b') === 'blocked' ? { ...boundary, models: [], default_model: '' } : boundary, empty_rule: url.searchParams.get('b') === 'blocked' ? 'models' : '', unavailable_engines: { gemini: 'Partyline cannot restrict its MCP servers' } };
      if (url.pathname.endsWith('/folders')) data = { folders: [{ path: '~/notes/' }] };
      if (url.pathname.endsWith('/models')) data = { listed: ['acme/secure-large', 'acme/standard'] };
      if (url.pathname.endsWith('/mcp')) data = { offers: [{ name: 'database', from: 'Local configuration' }] };
      if (url.pathname.endsWith('/picker')) data = { name: 'notes', valid: false, defaults: ask.rules.models_mode === 'any' ? ['acme/secure-large', 'acme/standard'] : ask.rules.models.length ? ['acme/secure-large'] : [] };
      if (url.pathname.endsWith('/plan')) data = { plans: (ask.folders || []).map((folder) => ({ folder, id: 'fixture-plan', steps: [] })), same: '', off_short: 'all other folders' };
      res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(data)); return;
    }
    const file = url.pathname.startsWith('/static/') ? path.join(__dirname, path.basename(url.pathname)) : path.join(__dirname, 'boundaries.html');
    res.setHeader('Content-Type', file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'text/html');
    res.setHeader('Content-Security-Policy', "default-src 'self'; script-src 'self'; style-src 'self'");
    res.end(fs.readFileSync(file));
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  try {
    chrome = spawn(process.env.CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', ['--headless', '--disable-gpu', '--no-first-run', '--no-default-browser-check', '--disable-crash-reporter', '--remote-debugging-port=0', '--user-data-dir=' + profile, 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] });
    const endpoint = await new Promise((resolve, reject) => {
      let log = ''; const timeout = setTimeout(() => reject(new Error('Chrome did not start: ' + log)), 15000);
      chrome.stderr.on('data', (b) => { log += b; const m = log.match(/DevTools listening on (ws:\/\/\S+)/); if (m) { clearTimeout(timeout); resolve(m[1]); } });
      chrome.on('error', (error) => { clearTimeout(timeout); reject(error); });
      chrome.on('exit', (code, signal) => { clearTimeout(timeout); reject(new Error('Chrome exited ' + (signal || code) + ': ' + log)); });
    });
    ws = new WebSocket(endpoint);
    await new Promise((resolve) => ws.addEventListener('open', resolve));
    let id = 0; const pending = new Map();
    ws.addEventListener('message', (event) => { const r = JSON.parse(event.data); if (pending.has(r.id)) { const { resolve, reject } = pending.get(r.id); pending.delete(r.id); r.error ? reject(new Error(JSON.stringify(r.error))) : resolve(r.result); } });
    const send = (method, params = {}, sessionId) => new Promise((resolve, reject) => { const n = ++id; pending.set(n, { resolve, reject }); ws.send(JSON.stringify({ id: n, method, params, sessionId })); });
    const { targetId } = await send('Target.createTarget', { url: 'about:blank' });
    const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true });
    const call = (m, p) => send(m, p, sessionId);
    await call('Page.bringToFront');
    const evaluate = async (expression) => { const r = await call('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true }); if (r.exceptionDetails) throw new Error(JSON.stringify(r.exceptionDetails)); return r.result.value; };
    async function wait(expression) { for (let i = 0; i < 100; i++) { if (await evaluate(expression)) return; await new Promise((r) => setTimeout(r, 25)); } throw new Error('Timed out: ' + expression); }
    async function load(query, width = 1200) {
      await call('Emulation.setDeviceMetricsOverride', { width, height: 1100, deviceScaleFactor: 1, mobile: false });
      await call('Page.navigate', { url: `http://127.0.0.1:${server.address().port}/boundaries?${query}` });
      await wait(`location.search === ${JSON.stringify('?' + query)} && document.readyState === 'complete' && document.getElementById('f-default')?.options.length === ${query === 'new' ? 3 : query === 'edit=blocked' ? 1 : 2} && document.querySelectorAll('#f-listed input').length >= 2`);
      if (query === 'edit=blocked') await wait('!document.getElementById("f-blocked").hidden');
      if (query === 'edit=pattern') await wait('document.getElementById("f-models").textContent.includes("Preserved rule: */secure")');
    }
    async function shot(name) {
      assert.equal(await evaluate('document.documentElement.scrollWidth > innerWidth'), false, 'horizontal overflow: ' + name);
      const { data } = await call('Page.captureScreenshot', { captureBeyondViewport: true });
      fs.writeFileSync(path.join(output, name + '.png'), Buffer.from(data, 'base64'));
    }
    await load('new');
    // Exercise the real completion, including Tab continuation and pointer acceptance.
    await evaluate('document.getElementById("f-folder").focus(); document.getElementById("f-folder").value = "~/no"; document.getElementById("f-folder").dispatchEvent(new Event("input"))');
    await wait('!!document.querySelector(".dropdown:not([hidden]) [role=option]")');
    await call('Input.dispatchKeyEvent', { type: 'keyDown', key: 'Tab', code: 'Tab', windowsVirtualKeyCode: 9 });
    await call('Input.dispatchKeyEvent', { type: 'keyUp', key: 'Tab', code: 'Tab', windowsVirtualKeyCode: 9 });
    assert.equal(await evaluate('document.getElementById("f-folder").value'), '~/notes/');
    assert.equal(await evaluate('document.getElementById("f-folders").textContent'), '');
    await wait('!!document.querySelector(".dropdown:not([hidden]) [role=option]")');
    await evaluate('document.querySelector(".dropdown:not([hidden]) [role=option]").dispatchEvent(new MouseEvent("mousedown", { bubbles: true, cancelable: true }))');
    await wait('document.getElementById("f-name").value === "notes" && document.getElementById("f-folders").textContent.includes("~/notes")');
    await wait('document.querySelector("#f-plan h3")?.textContent === "~/notes"');
    assert.equal(await evaluate('document.getElementById("f-limits").hidden'), true);
    assert.equal(await evaluate('document.getElementById("f-limits-edit").getAttribute("aria-expanded")'), 'false');
    assert.equal(await evaluate('document.getElementById("f-limits").getClientRects().length'), 0);
    await shot('create-collapsed');
    await evaluate('document.getElementById("f-limits-edit").focus()');
    assert.equal(await evaluate('document.activeElement.id'), 'f-limits-edit');
    await call('Input.dispatchKeyEvent', { type: 'keyDown', key: 'Enter', code: 'Enter', windowsVirtualKeyCode: 13, text: '\r', unmodifiedText: '\r' });
    await call('Input.dispatchKeyEvent', { type: 'keyUp', key: 'Enter', code: 'Enter', windowsVirtualKeyCode: 13 });
    assert.equal(await evaluate('document.getElementById("f-limits").hidden'), false);
    assert.equal(await evaluate('document.getElementById("f-limits-edit").getAttribute("aria-expanded")'), 'true');
    assert.equal(await evaluate('document.getElementById("f-limits").getClientRects().length > 0'), true);
    await shot('limits-any');
    await load('edit=pattern'); await evaluate('document.getElementById("f-limits-edit").click()'); await shot('limits-restricted');
    assert.equal(await evaluate('document.querySelector("#f-engines input:disabled").closest("label").textContent.includes("cannot restrict")'), true);
    await evaluate('document.querySelector("#f-listed input").focus(); document.querySelector("#f-listed input").click()');
    assert.equal(await evaluate('document.activeElement.getAttribute("data-focus")'), 'claude:acme/secure-large');
    await load('edit=blocked');
    assert.deepEqual(await evaluate('Array.from(document.getElementById("f-default").options, o => ({ value: o.value, text: o.textContent }))'), [{ value: '', text: 'Require a model at launch' }]);
    await shot('edit-blocked');
    await load('edit=pattern', 390); await evaluate('document.getElementById("f-limits-edit").click()'); await shot('phone');
    console.log('Five screenshots captured; disabled reasons, checkbox focus and 390px overflow checked: ' + output);
  } finally {
    ws?.close();
    if (chrome?.pid && chrome.exitCode === null && chrome.signalCode === null) {
      await new Promise((resolve) => { chrome.once('exit', resolve); chrome.kill(); });
    }
    await new Promise((resolve) => server.close(resolve));
    fs.rmSync(profile, { recursive: true, force: true });
  }
})().catch((error) => { console.error(error); process.exitCode = 1; });
