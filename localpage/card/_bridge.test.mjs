// node --test localpage/card/_bridge.test.mjs
// The bridge inside a card's frame, run against a small stand-in for the page: which answers it
// reports when the host asks, what card.setAnswer adds, the write-in, and putting answers back.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const source = readFileSync(new URL('./bridge.js', import.meta.url), 'utf8');

function element(tag, props = {}) {
  const el = {
    tagName: tag.toUpperCase(), attributes: {}, children: [], after: [], listeners: {}, hidden: false, className: '', textContent: '',
    disabled: false, checked: false, selected: false, multiple: false, value: '', name: '', parentNode: null,
    getAttribute(n) { return n in this.attributes ? this.attributes[n] : null; },
    setAttribute(n, v) { this.attributes[n] = String(v); },
    closest(sel) { let p = this; while (p) { if (p.tagName === sel.toUpperCase()) return p; p = p.parentNode; } return null; },
    insertAdjacentElement(where, other) { this.after.push(other); other.parentNode = this.parentNode; return other; },
    appendChild(child) { this.children.push(child); child.parentNode = this; return child; },
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
    dispatchEvent(event) { (this.listeners[event.type] || []).forEach((fn) => fn(event)); return true; },
    focus() {},
  };
  for (const [k, v] of Object.entries(props)) {
    if (k === 'type' || k.startsWith('data-')) el.attributes[k] = v; else el[k] = v;
  }
  if (el.tagName === 'SELECT') { el.options = props.options || []; el.options.forEach((o) => { o.parentNode = el; }); }
  return el;
}

// page loads the bridge over the given controls and returns what a test needs to drive it.
function page(controls) {
  const posted = [];
  const host = { postMessage(message) { posted.push(JSON.parse(JSON.stringify(message))); } };
  const listeners = {};
  const all = [];
  for (const c of controls) { all.push(c); if (c.options) all.push(...c.options); }
  const document = {
    readyState: 'complete', activeElement: null, listeners: {},
    documentElement: { getBoundingClientRect() { return { height: 123.4 }; } },
    createElement(tag) { return element(tag); },
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
    querySelectorAll(selector) {
      if (selector.startsWith('input[name]')) return controls.filter((c) => c.name && /^(INPUT|SELECT|TEXTAREA)$/.test(c.tagName));
      const marker = /^\[(data-card-[a-z-]+)\]$/.exec(selector);
      if (marker) return all.filter((c) => marker[1] in c.attributes);
      throw new Error('unexpected selector ' + selector);
    },
  };
  const window = {
    parent: host,
    RTCPeerConnection: function () {}, webkitRTCPeerConnection: function () {},
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
  };
  class Event { constructor(type) { this.type = type; } }
  const context = vm.createContext({ window, document, Event, setInterval() {}, Object, String, Math, JSON });
  vm.runInContext(source, context);
  const send = (data, source = host) => listeners.message.forEach((fn) => fn({ source, data }));
  return {
    posted, window, document,
    collect() { posted.length = 0; send({ type: 'collect' }); return posted.find((m) => m.type === 'answers').answers; },
    restore(answers) { send({ type: 'restore', answers }); },
    send,
    changed() { (document.listeners.change || []).forEach((fn) => fn({ type: 'change' })); },
  };
}

test('the WebRTC constructors are gone before a card script can run', () => {
  const p = page([]);
  for (const name of ['RTCPeerConnection', 'webkitRTCPeerConnection', 'RTCDataChannel']) {
    assert.equal(p.window[name], undefined, name);
    assert.throws(() => { 'use strict'; p.window[name] = function () {}; }, TypeError);
    assert.equal(Object.getOwnPropertyDescriptor(p.window, name).configurable, false);
  }
});

test('ready and size are reported as the host expects them', () => {
  const p = page([]);
  assert.deepEqual(p.posted, [{ type: 'ready' }, { type: 'size', height: '124' }]);
});

test('answers are the named form controls, with the usual value rules', () => {
  const p = page([
    element('input', { name: 'who', value: 'Sam' }),
    element('input', { value: 'no name' }),
    element('input', { name: 'off', value: 'x', disabled: true }),
    element('input', { type: 'radio', name: 'plan', value: 'basic' }),
    element('input', { type: 'radio', name: 'plan', value: 'pro', checked: true }),
    element('input', { type: 'checkbox', name: 'extras', value: 'sso', checked: true }),
    element('input', { type: 'checkbox', name: 'extras', value: 'audit' }),
    element('input', { type: 'checkbox', name: 'extras', value: 'sla', checked: true }),
    element('input', { type: 'checkbox', name: 'agree', value: 'on' }),
    element('input', { type: 'submit', name: 'go', value: 'Go' }),
    element('input', { type: 'file', name: 'upload', value: 'C:\\fakepath\\x' }),
    element('input', { type: 'hidden', name: 'variant', value: 'B' }),
    element('textarea', { name: 'notes', value: 'two\nlines' }),
    element('select', { name: 'region', options: [element('option', { value: 'eu' }), element('option', { value: 'us', selected: true })] }),
  ]);
  assert.deepEqual(p.collect(), { who: 'Sam', plan: 'pro', extras: 'sso\nsla', variant: 'B', notes: 'two\nlines', region: 'us' });
});

test('card.setAnswer adds answers, as strings, within bounds', () => {
  const p = page([element('input', { name: 'who', value: 'Sam' })]);
  const card = p.window.card;
  assert.equal(Object.isFrozen(card), true);
  assert.deepEqual(Object.keys(card), ['setAnswer']);
  assert.equal(card.setAnswer('sort', 'slowest first'), true);
  assert.equal(card.setAnswer('count', 3), true);
  assert.equal(card.setAnswer('who', 'from script'), true);
  assert.equal(card.setAnswer('', 'x'), false);
  assert.equal(card.setAnswer('n'.repeat(129), 'x'), false);
  card.setAnswer('long', 'x'.repeat(9000));
  const answers = p.collect();
  assert.equal(answers.sort, 'slowest first');
  assert.equal(answers.count, '3');
  assert.equal(answers.who, 'from script');
  assert.equal(answers.long.length, 8192);
  for (let i = 0; i < 80; i++) card.setAnswer('k' + i, '');
  assert.equal(Object.keys(p.collect()).length <= 64, true);
});

test('only the host is answered, and only for collect and restore', () => {
  const p = page([element('input', { name: 'who', value: 'Sam' })]);
  p.posted.length = 0;
  p.send({ type: 'collect' }, { postMessage() {} });
  p.send(null); p.send('collect'); p.send({ type: 'press', action: 'ok' });
  assert.deepEqual(p.posted, []);
});

test('a write-in reveals a text field and its text is the answer', () => {
  const other = element('input', { type: 'radio', name: 'pick', value: 'other', 'data-card-write-in': '' });
  const a = element('input', { type: 'radio', name: 'pick', value: 'a', checked: true, 'data-card-recommended': '' });
  const label = element('label'); label.appendChild(a);
  const p = page([a, other]);
  const text = other.after[0];
  assert.equal(text.className, 'card-write-in');
  assert.equal(text.hidden, true);
  assert.equal(label.children.some((c) => c.textContent === 'recommended'), true);
  assert.deepEqual(p.collect(), { pick: 'a' });
  a.checked = false; other.checked = true; p.changed();
  assert.equal(text.hidden, false);
  assert.deepEqual(p.collect(), { pick: 'other' });
  text.value = 'something else';
  assert.deepEqual(p.collect(), { pick: 'something else' });
});

test('restore puts answers back where the name still exists', () => {
  const a = element('input', { type: 'radio', name: 'pick', value: 'a', checked: true });
  const b = element('input', { type: 'radio', name: 'pick', value: 'b' });
  const other = element('input', { type: 'radio', name: 'mode', value: 'other', 'data-card-write-in': '' });
  const fast = element('input', { type: 'radio', name: 'mode', value: 'fast', checked: true });
  const notes = element('textarea', { name: 'notes', value: '' });
  const sso = element('input', { type: 'checkbox', name: 'extras', value: 'sso' });
  const sla = element('input', { type: 'checkbox', name: 'extras', value: 'sla', checked: true });
  const region = element('select', { name: 'region', options: [element('option', { value: 'eu', selected: true }), element('option', { value: 'us' })] });
  let heard = 0;
  notes.addEventListener('input', () => { heard++; });
  const p = page([a, b, fast, other, notes, sso, sla, region]);
  p.restore({ pick: 'b', notes: 'keep me', extras: 'sso', region: 'us', mode: 'my own way', gone: 'no such control', bad: 7 });
  assert.equal(heard, 1);
  assert.deepEqual(p.collect(), { pick: 'b', mode: 'my own way', notes: 'keep me', extras: 'sso', region: 'us' });
  assert.equal(other.after[0].value, 'my own way');
});
