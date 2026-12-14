// node --test localpage/card/_validate.test.mjs
// The host page's message validation, as a pure function. The file name starts with an
// underscore so it is not embedded in the binary.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const context = vm.createContext({});
vm.runInContext(readFileSync(new URL('./validate.js', import.meta.url), 'utf8'), context);
// Messages reach the host as structured clones: plain data. Build them inside the context.
const check = (json) => vm.runInContext(`JSON.stringify(cardMessage(${json}))`, context);
const accepted = (value) => JSON.parse(check(JSON.stringify(value)));

test('the three messages are accepted in a fixed shape', () => {
  assert.deepEqual(accepted({ type: 'ready' }), { type: 'ready' });
  assert.deepEqual(accepted({ type: 'size', height: '412' }), { type: 'size', height: 412 });
  assert.deepEqual(accepted({ type: 'answers', answers: { plan: 'b', notes: '' } }), { type: 'answers', answers: { plan: 'b', notes: '' } });
  assert.deepEqual(accepted({ type: 'answers', answers: {} }), { type: 'answers', answers: {} });
});

test('unknown types are dropped', () => {
  for (const type of ['action', 'result', 'press', 'submit', 'collect', 'restore', 'navigate', 'READY', '', 'ready ']) {
    assert.equal(accepted({ type }), null, type);
    assert.equal(accepted({ type, action: 'approve', answers: {} }), null, type);
  }
});

test('what is not a plain message is dropped', () => {
  for (const json of ['null', 'undefined', '"ready"', '1', 'true', '[]', '[{"type":"ready"}]', '({})', '({type: 1})', '({type: ["ready"]})', '(function(){})', '({type: {toString(){return "ready"}}})']) {
    assert.equal(check(json), 'null', json);
  }
});

test('extra fields are dropped with the message', () => {
  assert.equal(accepted({ type: 'ready', action: 'approve' }), null);
  assert.equal(accepted({ type: 'size', height: '10', width: '10' }), null);
  assert.equal(accepted({ type: 'answers', answers: {}, action: 'approve' }), null);
});

test('strings only', () => {
  assert.equal(accepted({ type: 'size', height: 412 }), null);
  assert.equal(accepted({ type: 'size', height: '4.5' }), null);
  assert.equal(accepted({ type: 'size', height: '-1' }), null);
  assert.equal(accepted({ type: 'size', height: '1e3' }), null);
  assert.equal(accepted({ type: 'answers', answers: { n: 1 } }), null);
  assert.equal(accepted({ type: 'answers', answers: { n: null } }), null);
  assert.equal(accepted({ type: 'answers', answers: { n: ['a'] } }), null);
  assert.equal(accepted({ type: 'answers', answers: { n: { toString: 'x' } } }), null);
  assert.equal(accepted({ type: 'answers', answers: ['a'] }), null);
  assert.equal(accepted({ type: 'answers', answers: 'a' }), null);
  assert.equal(accepted({ type: 'answers' }), null);
});

test('oversized messages are dropped', () => {
  assert.equal(accepted({ type: 'size', height: '100001' }), null);
  assert.equal(accepted({ type: 'size', height: '1234567' }), null);
  assert.notEqual(accepted({ type: 'size', height: '100000' }), null);
  assert.equal(accepted({ type: 'answers', answers: { n: 'x'.repeat(8193) } }), null);
  assert.notEqual(accepted({ type: 'answers', answers: { n: 'x'.repeat(8192) } }), null);
  assert.equal(accepted({ type: 'answers', answers: { ['n'.repeat(129)]: '' } }), null);
  assert.equal(accepted({ type: 'answers', answers: { '': 'x' } }), null);
  const many = {};
  for (let i = 0; i < 65; i++) many['n' + i] = '';
  assert.equal(accepted({ type: 'answers', answers: many }), null);
  delete many.n64;
  assert.notEqual(accepted({ type: 'answers', answers: many }), null);
});

test('answers are copied onto an object with no prototype', () => {
  assert.equal(vm.runInContext(`Object.getPrototypeOf(cardMessage({type: 'answers', answers: JSON.parse('{"__proto__": "x", "constructor": "y"}')}).answers)`, context), null);
  assert.equal(vm.runInContext(`JSON.stringify(cardMessage({type: 'answers', answers: JSON.parse('{"__proto__": "x"}')}).answers)`, context), '{"__proto__":"x"}');
});

// The size guard (validate.js) and the host page that uses it (host.js): a card cannot slide the
// host's buttons under the pointer by resizing its frame.
test('at most four size changes a second are applied, and the rest ignored', () => {
  const guard = vm.runInContext('cardSizeGuard()', context);
  assert.deepEqual([0, 10, 20, 30, 40, 500, 999].map((t) => guard.resize(t)), [true, true, true, true, false, false, false]);
  assert.equal(guard.resize(1000), true, 'the first change has left the last second');
  assert.equal(guard.resize(1001), false);
  assert.equal(guard.resize(1010), true);
  assert.equal(guard.resize(5000), true);
});

test('a press within half a second of an applied size change is ignored', () => {
  const guard = vm.runInContext('cardSizeGuard()', context);
  assert.equal(guard.pressable(0), true, 'no change yet');
  guard.resize(1000);
  assert.equal(guard.pressable(1000), false);
  assert.equal(guard.pressable(1499), false);
  assert.equal(guard.pressable(1500), true);
  // An ignored change moves nothing, so it does not hold presses back.
  for (const t of [2000, 2001, 2002, 2003]) guard.resize(t);
  assert.equal(guard.pressable(2600), true);
  assert.equal(guard.resize(2600), false);
  assert.equal(guard.pressable(2600), true);
});

// host loads validate.js and host.js over a stand-in page in the viewer's channel, with a clock the
// test moves, and returns what the test needs to drive it.
function host() {
  const hostSource = readFileSync(new URL('./host.js', import.meta.url), 'utf8');
  const validateSource = readFileSync(new URL('./validate.js', import.meta.url), 'utf8');
  const sent = [], listeners = {}, timers = [];
  let now = 0;
  const node = (tag) => ({
    tagName: tag.toUpperCase(), style: {}, hidden: false, disabled: false, children: [], listeners: {}, textContent: '', attributes: {},
    setAttribute(n, v) { this.attributes[n] = String(v); },
    appendChild(c) { this.children.push(c); return c; },
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
  });
  const ids = { 'card-data': node('script'), stage: node('div'), status: node('p'), actions: node('footer'), close: node('button'), title: node('h1') };
  ids['card-data'].textContent = JSON.stringify({ title: 't', width: 720, actions: [{ id: 'ok', label: 'OK' }], document: '', kept: {}, rev: 1, channel: 'viewer' });
  let frame = null;
  const frameWindow = {
    postMessage(message) {
      // The card answers the host's request for its answers at once.
      if (message.type === 'collect') listeners.message.forEach((fn) => fn({ source: frameWindow, data: { type: 'answers', answers: {} } }));
    },
  };
  const document = {
    title: '',
    getElementById(id) { return ids[id]; },
    querySelector() { return node('main'); },
    createElement(tag) { const el = node(tag); if (tag === 'iframe') { frame = el; el.contentWindow = frameWindow; } return el; },
  };
  const window = {
    webkit: { messageHandlers: { partyline: { postMessage(text) { sent.push(JSON.parse(text)); } } } },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
  };
  const page = vm.createContext({
    window, document, JSON, Object, Math, Promise, String, parseInt, Array,
    Date: { now: () => now },
    setTimeout(fn) { timers.push(fn); return timers.length; }, clearTimeout() {},
  });
  vm.runInContext(validateSource + '\n' + hostSource, page);
  const card = (data) => listeners.message.forEach((fn) => fn({ source: frameWindow, data }));
  const button = ids.actions.children[0];
  return {
    sent, button,
    at(t) { now = t; },
    height() { return frame.style.height; },
    card,
    async press(isTrusted) { button.listeners.click.forEach((fn) => fn({ isTrusted })); await new Promise((r) => setImmediate(r)); },
  };
}

test('the host applies at most four of a card\'s size changes a second', () => {
  const h = host();
  h.card({ type: 'ready' });
  const heights = [];
  for (let i = 0; i < 8; i++) { h.at(i * 10); h.card({ type: 'size', height: String(100 + i) }); heights.push(h.height()); }
  assert.deepEqual(heights, ['100px', '101px', '102px', '103px', '103px', '103px', '103px', '103px']);
  // The same height again is no change and is not counted.
  h.at(1005); h.card({ type: 'size', height: '103' });
  h.at(1006); h.card({ type: 'size', height: '120' });
  assert.equal(h.height(), '120px');
});

test('the host ignores a press made by script, or within half a second of a resize', async () => {
  const h = host();
  h.card({ type: 'ready' });
  h.at(10_000);
  await h.press(false);
  assert.equal(h.sent.filter((e) => e.event === 'result').length, 0, 'an untrusted click sent');
  h.card({ type: 'size', height: '300' });
  h.at(10_499);
  await h.press(true);
  assert.equal(h.sent.filter((e) => e.event === 'result').length, 0, 'a press just after a resize sent');
  h.at(10_500);
  await h.press(true);
  assert.deepEqual(h.sent.filter((e) => e.event === 'result'), [{ event: 'result', action: 'ok', answers: {}, rev: 1 }]);
});
