import { describe, expect, it } from 'vitest';
import { x25519 } from '@noble/curves/ed25519';
import vectors from '../../internal/mailbox/testdata/envelopes.json';
import { HandshakeState } from '../src/runtime/protocol/noise';
import { open, seal, split, join, prologue, MAX_CIPHERTEXT, type Message } from '../src/runtime/mailbox/envelope';
import { encode, MAX_PLAINTEXT } from '../src/runtime/mailbox/message';
import { compressRaw, decompress } from '../src/runtime/mailbox/zstd';

const unhex = (s: string): Uint8Array => Uint8Array.from(s.match(/../g) ?? [], b => parseInt(b, 16));
const hex = (b: Uint8Array) => Array.from(b, n => n.toString(16).padStart(2, '0')).join('');
const config = (v = vectors[0]) => ({ context: { machine: v.machine, route: v.route, sequence: BigInt(v.sequence) },
  machine: unhex(v.machinePrivate), phone: unhex(v.phonePrivate), messages: v.messages as Message[] });
const v = vectors[0];
const { context, machine, phone, messages } = config();
const machinePublic = x25519.getPublicKey(machine), phonePublic = x25519.getPublicKey(phone);
function encryptPayload(data: Uint8Array) {
  return new HandshakeState({ pattern: 'K', initiator: true, staticPrivate: machine,
    peerStatic: phonePublic, prologue: prologue(context) }).writeMessage(data);
}

describe('shared mailbox vectors', () => {
  for (const v of vectors) it(v.name, () => {
    const { context, machine, phone, messages } = config(v);
    expect(open(context, phone, x25519.getPublicKey(machine), unhex(v.ciphertext))).toEqual(messages);
    const h = new HandshakeState({ pattern: 'K', initiator: true, staticPrivate: machine,
      peerStatic: x25519.getPublicKey(phone), prologue: prologue(context), random: () => unhex(v.ephemeral) });
    expect(hex(h.writeMessage(unhex(v.compressed)))).toBe(v.ciphertext);
    expect(() => h.writeMessage()).toThrow();
    expect(open(context, phone, x25519.getPublicKey(machine), seal(context, machine, x25519.getPublicKey(phone), messages))).toEqual(messages);
    if (v.name === 'raw') {
      expect(compressRaw(encode(messages))).toEqual(unhex(v.compressed));
      expect(compressRaw(decompress(unhex(v.compressed)))).toEqual(unhex(v.compressed));
    }
  });
});

it('rejects the wrong phone, machine key, machine id, route and number', () => {
  const wire = unhex(v.ciphertext), wrong = new Uint8Array(32).fill(99);
  expect(() => open(context, wrong, machinePublic, wire)).toThrow();
  expect(() => open(context, phone, x25519.getPublicKey(wrong), wire)).toThrow();
  expect(() => open({ ...context, machine: context.machine + 'x' }, phone, machinePublic, wire)).toThrow();
  expect(() => open({ ...context, route: context.route + 'x' }, phone, machinePublic, wire)).toThrow();
  expect(() => open({ ...context, sequence: context.sequence - 1n }, phone, machinePublic, wire)).toThrow();
});

it('rejects every changed byte and every truncation', () => {
  const wire = unhex(v.ciphertext);
  for (let i = 0; i < wire.length; i++) {
    const bad = wire.slice(); bad[i] ^= 1;
    expect(() => open(context, phone, machinePublic, bad)).toThrow();
    expect(() => open(context, phone, machinePublic, wire.slice(0, i))).toThrow();
  }
});

it('uses fresh ephemerals and enforces sizes, keys and unambiguous context', () => {
  const first = seal(context, machine, phonePublic, messages), second = seal(context, machine, phonePublic, messages);
  expect(first.slice(0, 32)).not.toEqual(second.slice(0, 32));
  expect(open(context, phone, machinePublic, first)).toEqual(messages);
  expect(() => open(context, phone, machinePublic, new Uint8Array(MAX_CIPHERTEXT + 1))).toThrow('mailbox: invalid envelope size');
  expect(() => seal(context, new Uint8Array(31), phonePublic, messages)).toThrow();
  expect(() => seal(context, machine, new Uint8Array(32), messages)).toThrow();
  for (const sequence of [0n, -1n, 1n << 64n]) expect(() => prologue({ ...context, sequence })).toThrow();
  expect(prologue({ machine: 'ab', route: 'c', sequence: 1n })).not.toEqual(prologue({ machine: 'a', route: 'bc', sequence: 1n }));
});

it('splits, seals, opens and joins Unicode and escaped text within the envelope limit', () => {
  const message = { ...messages[0], text: '中文👋\x00<&\n'.repeat(15000) };
  const parts = split(message);
  expect(parts.length).toBeGreaterThan(1);
  const received = parts.flatMap((part, i) => {
    const c = { ...context, sequence: BigInt(i + 1) };
    const wire = seal(c, machine, phonePublic, [part]);
    expect(wire.length).toBeLessThanOrEqual(MAX_CIPHERTEXT);
    return open(c, phone, machinePublic, wire);
  });
  expect(join(received)).toEqual(message);
  expect(() => join(parts.slice(1))).toThrow();
  expect(() => join([parts[0], ...parts.slice(0, -1)])).toThrow();
  expect(() => join([...parts].reverse())).toThrow();
  for (const change of [{ text: parts[1].text.slice(0, -1) }, { text: parts[1].text + 'x' }, { rev: parts[1].rev + 1 },
    { part: { ...parts[1].part!, sha256: '0'.repeat(64) } }]) {
    const bad = [...parts]; bad[1] = { ...bad[1], ...change };
    expect(() => join(bad)).toThrow();
  }
  expect(join(split(messages[0]))).toEqual(messages[0]);
  expect(join([vectors[2].messages[0], vectors[3].messages[0]] as Message[]).text).toBe('first 👋last 中文');
});

it('rejects malformed schemas and bounded decompression failures', () => {
  for (const data of [[], {}, [null], [{}], [{ ...messages[0], text: undefined }], [{ ...messages[0], rev: -1 }],
    [{ ...messages[0], v: 2 }], [{ ...messages[0], kind: 'unknown' }], [{ ...messages[0], rev: 2 ** 53 }],
    [{ ...messages[0], text: '\ud800' }], [{ ...messages[0], text: null }]]) {
    const wire = encryptPayload(compressRaw(new TextEncoder().encode(JSON.stringify(data))));
    expect(() => open(context, phone, machinePublic, wire)).toThrow();
  }
  for (const compressed of [new Uint8Array([1, 2, 3]), unhex(v.compressed).slice(0, 5),
    new Uint8Array([0x28, 0xb5, 0x2f, 0xfd, 0xa0, 1, 0, 0, 1]), // oversized size
    new Uint8Array([0x28, 0xb5, 0x2f, 0xfd, 0, 255, 1, 0, 0])]) { // oversized window
    expect(() => open(context, phone, machinePublic, encryptPayload(compressed))).toThrow();
  }
  expect(() => encode([{ ...messages[0], text: 'x'.repeat(MAX_PLAINTEXT + 1) }])).toThrow();
  expect(() => seal(context, machine, phonePublic, [{ ...messages[0], text: 'x'.repeat(40000) }])).toThrow('split required');
  expect(() => split({ ...messages[0], part: { index: 0, total: 2, sha256: '0'.repeat(64) } })).toThrow();
});

it('rejects streamed expansion past the limit and keeps parser errors free of plaintext', () => {
  const blocks = Array.from({ length: 65 }, (_, i) => {
    const header = 131072 * 8 + 2 + Number(i === 64);
    return [header & 255, (header >>> 8) & 255, header >>> 16, 65];
  });
  const bomb = new Uint8Array([0x28, 0xb5, 0x2f, 0xfd, 0, 0x50, ...blocks.flat()]);
  expect(() => open(context, phone, machinePublic, encryptPayload(bomb))).toThrow();
  const wire = encryptPayload(compressRaw(new TextEncoder().encode('private message text')));
  expect(() => open(context, phone, machinePublic, wire)).toThrow('mailbox: invalid payload');
});

it('preserves a leading BOM in every string and in shared split fragments', () => {
  const message: Message = { v: 1, conversation: '\ufeffchat', id: '\ufeffid', rev: 0,
    at: '\ufefftime', kind: 'chat', engine: '\ufeffengine', title: '\ufefftitle', text: '\ufefftext' };
  expect(open(context, phone, machinePublic, seal(context, machine, phonePublic, [message]))).toEqual([message]);
  const parts = vectors.filter(v => v.name.startsWith('bom-part-')).map(v => v.messages[0]) as Message[];
  expect(join(parts).text).toBe('first \ufefflast');
});

it('rejects case aliases and unknown fields in messages and parts', () => {
  const part = { index: 1, total: 2, sha256: '0'.repeat(64) };
  for (const message of [{ ...messages[0], Text: 'replacement' }, { ...messages[0], extra: true },
    ...['Index', 'Total', 'SHA256', 'extra'].map(key => ({ ...messages[0], part: { ...part, [key]: 1 } }))]) {
    expect(() => open(context, phone, machinePublic, encryptPayload(compressRaw(new TextEncoder().encode(JSON.stringify([message])))))).toThrow();
  }
});

it('requires the standard fields for gap messages', () => {
  const gap = { ...messages[0], kind: 'gap' };
  for (const key of ['v', 'conversation', 'id', 'rev', 'at', 'kind', 'text']) {
    const incomplete = { ...gap } as Record<string, unknown>;
    delete incomplete[key];
    expect(() => open(context, phone, machinePublic, encryptPayload(compressRaw(new TextEncoder().encode(JSON.stringify([incomplete])))))).toThrow();
  }
});
