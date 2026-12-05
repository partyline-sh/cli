import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { MailboxController, type MailboxState } from '../src/runtime/mailbox/controller';
import { deviceMailbox, deliverySettings, mailboxTransport } from '../src/runtime/mailbox/device';
import { importInbox } from '../src/runtime/mailbox/inbox';
import { MailboxStore } from '../src/runtime/mailbox/store';
import { MemoryDatabase } from './mailbox-fake';
import type { PairedComputer } from '../src/runtime/storage';
import { emptyHistory } from '../src/runtime/history-cache';
vi.mock('../src/runtime/mailbox/inbox', () => ({ importInbox: vi.fn(async () => {}) }));
vi.mock('../src/runtime/mailbox/inbox-transport', () => ({ inboxTransport: (computer: PairedComputer, token: string) => mailboxTransport(computer, token) }));
vi.mock('../src/runtime/mailbox/push', () => ({ PushDelivery: class { on(...args: unknown[]) { mocks.pushOn(...args); } off(...args: unknown[]) { mocks.pushOff(...args); } result(...args: unknown[]) { return mocks.pushResult(...args); } retry() {} prune() {} disconnect() {} dispose() {} } }));
const mocks = vi.hoisted(() => ({ settings: new Map<string, { token: string; on: boolean }>(),
  store: null as unknown, list: vi.fn(), ack: vi.fn(), pushOn: vi.fn(), pushOff: vi.fn(), pushResult: vi.fn() }));
vi.mock('../src/runtime/mailbox/device', () => ({
  deviceMailbox: vi.fn(async () => mocks.store), tokenDigest: () => 'd'.repeat(64),
  deliverySettings: {
    load: vi.fn(async (id: string) => mocks.settings.get(id)),
    save: vi.fn(async (id: string, on: boolean) => { const value = { token: 'e'.repeat(64), on }; mocks.settings.set(id, value); return value; }),
    forget: vi.fn(async (id: string) => { mocks.settings.delete(id); }),
  },
  mailboxTransport: vi.fn(() => ({ list: mocks.list, ack: mocks.ack })),
}));
vi.mock('../src/runtime/mailbox/envelope', () => ({
  MAX_CIPHERTEXT: 32768,
  open: () => [{ v: 1, conversation: 'chat', id: 'a', rev: 0, at: 'today', kind: 'chat', text: 'saved' }],
  join: (parts: unknown[]) => parts[0],
}));
const computer = { machine: 'a'.repeat(32), phone: 'b'.repeat(32), private: 'AA==', public: 'AA==', relay: 'https://relay.test' } as PairedComputer;
let controller: MailboxController, states: MailboxState[], db: MemoryDatabase, store: MailboxStore;
const send = vi.fn(), history = vi.fn(async () => emptyHistory());
beforeEach(async () => {
  vi.useFakeTimers(); vi.clearAllMocks(); mocks.settings.clear(); states = []; db = new MemoryDatabase();
  store = new MailboxStore(db, { unlock: async () => {}, encrypt: async (_s, value) => JSON.stringify(value), decrypt: async (_s, value) => JSON.parse(value) });
  mocks.store = store; await store.initialize();
  mocks.list.mockResolvedValue({ envelopes: [], tombstones: [], ack: 0, high: 0 }); mocks.ack.mockResolvedValue(undefined);
  controller = new MailboxController((_id, state) => states.push(state), send, history);
});
afterEach(() => { controller.dispose(); vi.useRealTimers(); });
it('leaves old versions unchanged, with no token creation, store or HTTP calls', async () => {
  await controller.start([computer]); await controller.connected(computer, []); controller.foreground(true);
  await vi.advanceTimersByTimeAsync(15000);
  expect(mocks.pushOn).not.toHaveBeenCalled(); expect(mocks.pushOff).not.toHaveBeenCalled();
  expect(send).not.toHaveBeenCalled(); expect(deviceMailbox).not.toHaveBeenCalled(); expect(mailboxTransport).not.toHaveBeenCalled();
  await expect(controller.set(computer.machine, true)).rejects.toThrow('Update and connect'); expect(deliverySettings.save).not.toHaveBeenCalled();
});
it('opt-in persists before sending only the digest, registers on reconnect and handles refusal', async () => {
  await controller.connected(computer, ['mailbox']); await controller.set(computer.machine, true);
  expect(mocks.settings.get(computer.machine)?.on).toBe(true);
  expect(send).toHaveBeenLastCalledWith(computer.machine, expect.objectContaining({ type: 'delivery_set', data: { on: true, digest: 'd'.repeat(64) } }));
  expect(JSON.stringify(send.mock.calls)).not.toContain('e'.repeat(64));
  const id = send.mock.calls.at(-1)![1].id;
  expect(controller.result(computer.machine, { type: 'delivery_result', id: 'wrong', status: 'ok' })).toBe(false);
  expect(controller.result(computer.machine, { type: 'delivery_result', id, status: 'refused' })).toBe(true);
  expect(states.at(-1)?.error).toContain('refused');
  await controller.connected(computer, ['mailbox']); expect(send).toHaveBeenCalledTimes(2);
  await controller.set(computer.machine, false);
  expect(send).toHaveBeenLastCalledWith(computer.machine, expect.objectContaining({ data: { on: false, digest: '' } }));
});
it('syncs on launch, foreground and reconnect, with one-time migration and no input resend', async () => {
  mocks.settings.set(computer.machine, { token: 'e'.repeat(64), on: true });
  await controller.start([computer]); expect(mocks.list).toHaveBeenCalledTimes(1);
  controller.foreground(true); await vi.advanceTimersByTimeAsync(0); expect(mocks.list).toHaveBeenCalledTimes(2);
  await controller.connected(computer, ['mailbox']); expect(mocks.list).toHaveBeenCalledTimes(3);
  expect(history).toHaveBeenCalledTimes(1); expect(await store.position(computer.machine)).toBe(0);
  expect(send.mock.calls.every(([, m]) => m.type === 'delivery_set')).toBe(true);
});
it('renders durable history offline and keeps a storage warning when sync fails', async () => {
  mocks.settings.set(computer.machine, { token: 'e'.repeat(64), on: true });
  await store.save(`${computer.machine}:${computer.phone}`, { envelopes: [{ seq: 1, data: 'A'.repeat(64) }], tombstones: [], ack: 0, high: 1 });
  mocks.list.mockRejectedValue(Error('network may contain a secret'));
  await controller.start([computer]);
  expect(states.at(-1)?.messages[0].message?.text).toBe('saved');
  expect(states.at(-1)?.error).toContain('storage'); expect(JSON.stringify(states)).not.toContain('network may contain a secret');
});
it('waits for sync before deleting receipts and token, and discards late list responses', async () => {
  mocks.settings.set(computer.machine, { token: 'e'.repeat(64), on: true });
  let respond!: (value: unknown) => void;
  mocks.list.mockImplementationOnce(() => new Promise(resolve => { respond = resolve; }));
  const start = controller.start([computer]);
  await vi.waitFor(() => expect(mocks.list).toHaveBeenCalled());
  const forget = controller.forget(computer.machine);
  respond({ envelopes: [{ seq: 1, data: 'A'.repeat(64) }], tombstones: [], ack: 0, high: 1 });
  await Promise.all([start, forget]);
  expect(await store.receipts(computer.machine)).toEqual([]); expect(await store.fallback(computer.machine)).toBeUndefined();
  expect(mocks.settings.size).toBe(0); expect(mocks.ack).not.toHaveBeenCalled();
});
it('does not let a damaged legacy cache block authoritative saved messages', async () => {
  mocks.settings.set(computer.machine, { token: 'e'.repeat(64), on: true });
  history.mockRejectedValueOnce(Error('corrupt old cache'));
  mocks.list.mockResolvedValueOnce({ envelopes: [{ seq: 1, data: 'A'.repeat(64) }], tombstones: [], ack: 0, high: 1 });
  await controller.start([computer]);
  expect(states.at(-1)?.messages[0].message?.text).toBe('saved');
  expect(mocks.ack).toHaveBeenCalledWith(1);
});
it('publishes saved messages before waiting for a slow or offline relay', async () => {
  mocks.settings.set(computer.machine, { token: 'e'.repeat(64), on: true });
  await store.save(`${computer.machine}:${computer.phone}`, { envelopes: [{ seq: 1, data: 'A'.repeat(64) }], tombstones: [], ack: 0, high: 1 });
  let reject!: (reason: Error) => void;
  mocks.list.mockImplementationOnce(() => new Promise((_resolve, fail) => { reject = fail; }));
  const start = controller.start([computer]);
  await vi.waitFor(() => expect(mocks.list).toHaveBeenCalled());
  expect(states.at(-1)?.messages[0].message?.text).toBe('saved');
  reject(Error('offline')); await start;
});
it('retries delivery and mute until matching Mac confirmations, without muting sync or sending input', async () => {
  await controller.connected(computer, ['mailbox']); await controller.set(computer.machine, true);
  await controller.mute(computer.machine, 'chat', true);
  const set = send.mock.calls.find(([, m]) => m.type === 'delivery_set')![1];
  const mute = send.mock.calls.find(([, m]) => m.type === 'delivery_mute')![1];
  controller.foreground(true); await vi.advanceTimersByTimeAsync(15000);
  expect(send.mock.calls.filter(([, m]) => m.id === set.id)).toHaveLength(2);
  expect(send.mock.calls.filter(([, m]) => m.id === mute.id)).toHaveLength(2);
  expect(mocks.list.mock.calls.length).toBeGreaterThan(1);
  controller.result(computer.machine, { type: 'delivery_result', id: set.id, status: 'ok' });
  controller.result(computer.machine, { type: 'delivery_result', id: mute.id, status: 'ok' });
  await vi.advanceTimersByTimeAsync(15000);
  expect(send.mock.calls.filter(([, m]) => m.id === mute.id)).toHaveLength(2);
  expect(states.at(-1)?.preferences?.chat).toMatchObject({ muted: true, pending: false });
  expect(send.mock.calls.every(([, m]) => ['delivery_set', 'delivery_mute'].includes(m.type))).toBe(true);
  await controller.read(computer.machine, 'chat', { a: 2 });
  await controller.read(computer.machine, 'chat', { a: 1 });
  expect((await store.preferences.load(computer.machine)).chat.read).toEqual({ a: 2 });
  expect(send.mock.calls.filter(([, m]) => m.id === set.id)).toHaveLength(2);
});
it('restores pending mute across restart and keeps stale confirmations from undoing a newer preference', async () => {
  await controller.connected(computer, ['mailbox']); await controller.set(computer.machine, true);
  await controller.mute(computer.machine, 'chat', true);
  const old = send.mock.calls.at(-1)![1];
  await controller.mute(computer.machine, 'chat', false);
  expect(controller.result(computer.machine, { type: 'delivery_result', id: old.id, status: 'ok' })).toBe(false);
  controller.dispose(); send.mockClear();
  controller = new MailboxController((_id, state) => states.push(state), send, history);
  await controller.start([computer]); await controller.connected(computer, ['mailbox']);
  expect(send).toHaveBeenCalledWith(computer.machine, expect.objectContaining({ type: 'delivery_mute', data: { on: false, conversation: 'chat' } }));
  await controller.forget(computer.machine);
  expect(await store.preferences.load(computer.machine)).toEqual({});
});
it('keeps pending commands through a disconnected send, retries after refusal and keeps read state separate', async () => {
  await controller.connected(computer, ['mailbox']);
  send.mockImplementationOnce(() => { throw Error('connection contains secret'); });
  await controller.set(computer.machine, true);
  const command = send.mock.calls.at(-1)![1];
  controller.result(computer.machine, { type: 'delivery_result', id: command.id, status: 'refused' });
  controller.foreground(true); await vi.advanceTimersByTimeAsync(15000);
  expect(send.mock.calls.filter(([, m]) => m.id === command.id)).toHaveLength(2);
  expect(JSON.stringify(states)).not.toContain('connection contains secret');
  await controller.read(computer.machine, 'chat', { one: 1 });
  expect(await store.position(computer.machine)).toBe(0);
  expect(send.mock.calls.every(([, m]) => m.type === 'delivery_set')).toBe(true);
});

it('does not resend a confirmed mute on reconnect or after restart', async () => {
  await controller.connected(computer, ['mailbox']); await controller.mute(computer.machine, 'chat', true);
  const mute = send.mock.calls.find(([, m]) => m.type === 'delivery_mute')![1];
  controller.result(computer.machine, { type: 'delivery_result', id: mute.id, status: 'ok' });
  await store.preferences.idle(); send.mockClear();
  await controller.connected(computer, ['mailbox']);
  expect(send.mock.calls.filter(([, m]) => m.type === 'delivery_mute')).toHaveLength(0);
  controller.dispose(); controller = new MailboxController((_id, state) => states.push(state), send, history);
  await controller.start([computer]); await controller.connected(computer, ['mailbox']);
  controller.foreground(true); await vi.advanceTimersByTimeAsync(30000);
  expect(send.mock.calls.filter(([, m]) => m.type === 'delivery_mute')).toHaveLength(0);
});

it('wires explicit opt-in, reconnect, push results, off and unpair through the capability-gated controller', async () => {
  await controller.connected(computer, ['mailbox']); await controller.set(computer.machine, true);
  expect(mocks.pushOn).toHaveBeenLastCalledWith(computer.machine, true);
  await controller.connected(computer, ['mailbox']); expect(mocks.pushOn).toHaveBeenLastCalledWith(computer.machine);
  mocks.pushResult.mockReturnValueOnce(true);
  expect(controller.result(computer.machine, { type: 'push_result', id: 'push-id', status: 'ok' })).toBe(true);
  await controller.set(computer.machine, false); expect(mocks.pushOff).toHaveBeenLastCalledWith(computer.machine);
  mocks.pushOff.mockClear(); await controller.forget(computer.machine); expect(mocks.pushOff).toHaveBeenCalledWith(computer.machine);
});

it('keeps saved history readable if importing the extension inbox fails, without fetching or acknowledging', async () => {
  mocks.settings.set(computer.machine, { token: 'e'.repeat(64), on: true });
  await store.save(`${computer.machine}:${computer.phone}`, { envelopes: [{ seq: 1, data: 'A'.repeat(64) }], tombstones: [], ack: 0, high: 1 });
  vi.mocked(importInbox).mockRejectedValueOnce(Error('SQLITE_FULL'));
  await controller.start([computer]);
  expect(states.at(-1)?.messages[0].message?.text).toBe('saved');
  expect(states.at(-1)?.error).toContain('storage is full');
  expect(mocks.list).not.toHaveBeenCalled(); expect(mocks.ack).not.toHaveBeenCalled();
});
