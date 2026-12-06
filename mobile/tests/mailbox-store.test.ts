import { beforeEach, expect, it, vi } from 'vitest';
import { base64 } from '@scure/base';
import { MemoryDatabase } from './mailbox-fake';
import { MailboxStore, type Batch } from '../src/runtime/mailbox/store';
import { MailboxSync } from '../src/runtime/mailbox/sync';
import { messageCipher } from '../src/runtime/mailbox/cipher';
import { savedMessages } from '../src/runtime/mailbox/view';
import { x25519 } from '@noble/curves/ed25519';
import { seal, open, split, type Message } from '../src/runtime/mailbox/envelope';
const secrets = vi.hoisted(() => new Map<string, string>());
vi.mock('expo-secure-store', () => ({ WHEN_UNLOCKED_THIS_DEVICE_ONLY: 'unlocked',
  getItemAsync: vi.fn(async (key: string) => secrets.get(key) ?? null),
  setItemAsync: vi.fn(async (key: string, value: string) => { secrets.set(key, value); }) }));
const data = (n: number) => base64.encode(new Uint8Array(48).fill(n));
const message = (id = 'a', rev = 0, text = 'private message'): Message => ({ v: 1, conversation: 'codex:session', id, rev, at: '2026-12-03', kind: 'agent', text });
const batch = (seq = 1): Batch => ({ envelopes: [{ seq, data: data(seq) }], ack: seq - 1, high: seq, tombstones: [] });
let db: MemoryDatabase, store: MailboxStore;
beforeEach(async () => { secrets.clear(); db = new MemoryDatabase(); store = new MailboxStore(db, messageCipher); await store.initialize(); });
it('rolls back every interrupted receipt, position and commit write, then retries safely', async () => {
  const b: Batch = { envelopes: [{ seq: 1, data: data(1) }, { seq: 2, data: data(2) }], tombstones: [], ack: 0, high: 2 };
  for (const failAt of [1, 2, 3, 4]) {
    db = new MemoryDatabase(); store = new MailboxStore(db, messageCipher); db.failAt = failAt;
    await expect(store.save('mac', b)).rejects.toThrow('SQLITE_FULL');
    expect(await store.position('mac')).toBe(0); expect(await store.receipts('mac')).toEqual([]);
    db.failAt = 0; expect(await store.save('mac', b)).toBe(2);
    expect(await store.save('mac', b)).toBe(2); expect((await store.receipts('mac')).length).toBe(2);
  }
});
it('stops before ack on full storage, and sync repeats safely after an interrupted write', async () => {
  const transport = { list: vi.fn(async () => batch()), ack: vi.fn(async () => {}) };
  const sync = new MailboxSync('mac', store, transport); db.failAt = 2;
  await expect(sync.run()).rejects.toThrow('Phone storage is full'); expect(transport.ack).not.toHaveBeenCalled();
  db.failAt = 0; await sync.run(); expect(transport.ack).toHaveBeenCalledWith(1);
});
it('retries a lost ack from durable position and serializes concurrent sync calls', async () => {
  let calls = 0;
  const transport = { list: vi.fn(async (after: number) => after ? { ...batch(), envelopes: [] } : batch()),
    ack: vi.fn(async () => { if (++calls === 1) throw Error('lost response'); }) };
  const sync = new MailboxSync('mac', store, transport);
  const first = sync.run(); expect(sync.run()).toBe(first);
  await expect(first).rejects.toThrow('lost response'); expect(await store.position('mac')).toBe(1);
  await new MailboxSync('mac', new MailboxStore(db, messageCipher), transport).run();
  expect(transport.list).toHaveBeenLastCalledWith(1); expect(transport.ack).toHaveBeenCalledTimes(2);
});
it('drains pages and refuses missing sequences or an ack ahead of local receipts', async () => {
  const ack = vi.fn(async () => {});
  const list = vi.fn(async (after: number) => after ? { ...batch(2) } : { ...batch(), high: 2 });
  await new MailboxSync('mac', store, { list, ack }).run(); expect(ack.mock.calls).toEqual([[1], [2]]);
  await expect(store.save('other', batch(2))).rejects.toThrow('receipt is missing');
  await expect(store.save('other', { ...batch(2), ack: 0 })).rejects.toThrow('sequence gap');
  expect(await store.position('other')).toBe(0);
});
it('saves locked ciphertext exactly and opens it after unlock with encrypted local bodies', async () => {
  await store.save('mac', batch());
  expect((await store.receipts('mac'))[0].data).toBe(data(1));
  const locked = savedMessages(await store.messages('mac')); expect(locked[0].notice).toContain('could not be opened');
  await store.openSaved('mac', () => [message()]);
  expect(JSON.stringify([...db.receipts.values()])).not.toContain('private message');
  expect(JSON.stringify([...secrets.values()])).not.toContain('private message');
  expect(savedMessages(await new MailboxStore(db, messageCipher).messages('mac'))[0].message).toEqual(message());
});
it('keeps saved ciphertext if opening or local encryption fails', async () => {
  await store.save('mac', batch());
  await store.openSaved('mac', () => { throw Error('damaged envelope'); });
  expect((await store.receipts('mac'))[0].opened).toBeNull();
  const encryption = vi.spyOn(messageCipher, 'encrypt').mockRejectedValueOnce(Error('keychain locked'));
  await expect(store.openSaved('mac', () => [message()])).rejects.toThrow('keychain locked');
  expect((await store.receipts('mac'))[0].opened).toBeNull(); encryption.mockRestore();
  await store.openSaved('mac', () => [message()]); expect((await store.messages('mac'))[0].messages).toEqual([message()]);
});
it('does not open received envelopes while the device key is locked', async () => {
  await store.save('mac', batch());
  const secure = await import('expo-secure-store');
  vi.mocked(secure.getItemAsync).mockRejectedValueOnce(Error('device locked'));
  const open = vi.fn(() => [message()]);
  await expect(store.openSaved('mac', open)).rejects.toThrow('device locked');
  expect(open).not.toHaveBeenCalled();
  await store.openSaved('mac', open); expect(open).toHaveBeenCalledTimes(1);
});
it('authenticates local bodies against computer and sequence; uses fresh nonces', async () => {
  const a = await messageCipher.encrypt('a:1', [message()]), b = await messageCipher.encrypt('a:1', [message()]);
  expect(a).not.toBe(b); expect(JSON.stringify(a)).not.toContain('private message');
  await expect(messageCipher.decrypt('b:1', a)).rejects.toThrow('could not be opened');
  await expect(messageCipher.decrypt('a:2', a)).rejects.toThrow('could not be opened');
  secrets.clear(); await expect(messageCipher.decrypt('a:1', a)).rejects.toThrow('could not be opened');
});
it('keeps ordered tombstones including a single missing envelope, and explicit message gaps', async () => {
  await store.save('mac', { envelopes: [{ seq: 4, data: data(4) }], tombstones: [{ from: 1, to: 3 }], ack: 0, high: 4 });
  await store.openSaved('mac', () => [{ ...message(), kind: 'gap', text: 'expired at source' }]);
  const rows = savedMessages(await store.messages('mac'));
  expect(rows[0].notice).toContain('1–3 are unavailable'); expect(rows[1].message?.kind).toBe('gap');
  await store.save('other', { envelopes: [], tombstones: [{ from: 1, to: 1 }], ack: 0, high: 1 });
  expect(savedMessages(await store.messages('other'))[0].notice).toContain('unavailable');
});
it('refuses changed retries, malformed sizes, overlapping ranges and unsafe sequences atomically', async () => {
  await store.save('mac', batch());
  await expect(store.save('mac', { ...batch(), envelopes: [{ seq: 1, data: data(2) }] })).rejects.toThrow('conflict');
  for (const b of [{ ...batch(), high: 2 ** 53 }, { ...batch(), envelopes: [{ seq: 1, data: 'bad' }] },
    { ...batch(), tombstones: [{ from: 1, to: 2 }], high: 2 }]) await expect(store.save('mac', b)).rejects.toThrow();
  expect(await store.position('mac')).toBe(1);
});
it('imports cache once without receipts or position, and keeps it as a read-only fallback', async () => {
  const old = { version: 1 as const, screens: [], chat: { receivedAt: 1, messages: [] } };
  await store.importFallback('mac', old); await store.importFallback('mac', { version: 1, screens: [] });
  expect(await store.fallback('mac')).toEqual(old); expect(await store.position('mac')).toBe(0);
  expect(await store.receipts('mac')).toEqual([]);
});
it('deletes one computer atomically, retries partial deletion, and never resurrects opened rows', async () => {
  await store.save('mac', batch()); await store.save('other', batch()); await store.importFallback('mac', { version: 1, screens: [] });
  for (let step = 1; step <= 4; step++) {
    db.failAt = db.writes + step;
    await expect(store.forget('mac')).rejects.toThrow(); expect(await store.position('mac')).toBe(1);
  }
  db.failAt = 0; await store.forget('mac'); await store.forget('mac');
  await store.openSaved('mac', () => [message()]); expect(await store.receipts('mac')).toEqual([]);
  expect(await store.position('mac')).toBe(0); expect(await store.fallback('mac')).toBeUndefined(); expect(await store.position('other')).toBe(1);
});
it('deduplicates revisions in receipt order and shows incomplete split messages', () => {
  const parts = split(message('long', 0, 'text'.repeat(10000)));
  const rows = [{ seq: 1, end: 1, messages: [message()] }, { seq: 2, end: 2, messages: [message('b')] },
    { seq: 3, end: 3, messages: [message('a', 2, 'edited')] }, { seq: 4, end: 4, messages: [message('a', 1), parts[0]] }];
  let result = savedMessages(rows);
  expect(result.map(r => r.message?.id)).toEqual(['a', 'b', undefined]); expect(result[0].message?.text).toBe('edited');
  expect(result[2].notice).toContain('incomplete');
  result = savedMessages([...rows, ...parts.slice(1).map((p, i) => ({ seq: i + 5, end: i + 5, messages: [p] }))]);
  expect(result[2].message?.text).toBe('text'.repeat(10000));
});
it('keeps per-phone positions separate across re-pairing, preserves archive order, and deletes all routes on unpair', async () => {
  await store.save('mac:phone1', batch());
  await store.openSaved('mac:phone1', () => [message('old')]);
  await store.save('mac:phone2', batch());
  await store.openSaved('mac:phone2', () => [message('new')]);
  expect(await store.position('mac:phone1')).toBe(1); expect(await store.position('mac:phone2')).toBe(1);
  expect(savedMessages(await store.messages('mac')).map(row => row.message?.id)).toEqual(['old', 'new']);
  await store.forget('mac'); expect(await store.messages('mac')).toEqual([]); expect(await store.position('mac:phone2')).toBe(0);
});
it('saves a real Noise envelope before acknowledgement and reads it offline after unlock', async () => {
  const machineKey = new Uint8Array(32).fill(1), phoneKey = new Uint8Array(32).fill(2);
  const context = { machine: 'mac', route: 'phone', sequence: 1n };
  const ciphertext = base64.encode(seal(context, machineKey, x25519.getPublicKey(phoneKey), [message()]));
  const ack = vi.fn(async () => { expect((await store.receipts('mac:phone'))[0].data).toBe(ciphertext); });
  await new MailboxSync('mac:phone', store, { list: async () => ({ ...batch(), envelopes: [{ seq: 1, data: ciphertext }] }), ack }).run();
  expect(ack).toHaveBeenCalledWith(1);
  await store.openSaved('mac:phone', (seq, data) => open({ ...context, sequence: BigInt(seq) }, phoneKey, x25519.getPublicKey(machineKey), base64.decode(data)));
  expect(savedMessages(await store.messages('mac'))[0].message).toEqual(message());
});
it('encrypts conversation read and mute preferences in the mailbox store and deletes them on unpair', async () => {
  await store.preferences.change('mac', value => { value['private-conversation'] = { read: { 'private-message': 3 }, muted: true, pending: true }; });
  expect(JSON.stringify([...db.preferences.values()])).not.toContain('private-conversation');
  expect(JSON.stringify([...db.preferences.values()])).not.toContain('private-message');
  const reopened = new MailboxStore(db, messageCipher);
  expect((await reopened.preferences.load('mac'))['private-conversation']).toEqual({ read: { 'private-message': 3 }, muted: true, pending: true });
  await store.forget('mac'); expect(await reopened.preferences.load('mac')).toEqual({});
});
