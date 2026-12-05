import { beforeEach, expect, it, vi } from 'vitest';
import { importInbox, sharedSettings } from '../src/runtime/mailbox/inbox';
import { MailboxStore } from '../src/runtime/mailbox/store';
import { MemoryDatabase } from './mailbox-fake';
import type { PairedComputer } from '../src/runtime/storage';
const mocks = vi.hoisted(() => ({ read: vi.fn(), commit: vi.fn(), os: 'ios', get: vi.fn(), set: vi.fn(), forget: vi.fn() }));
vi.mock('react-native', () => ({ Platform: { get OS() { return mocks.os; } } }));
vi.mock('expo', () => ({ requireNativeModule: () => ({ inboxRead: mocks.read, inboxCommit: mocks.commit,
  deliveryGet: mocks.get, deliverySet: mocks.set, deliveryForget: mocks.forget }) }));
const computer = { machine: 'a'.repeat(32), phone: 'b'.repeat(32) } as PairedComputer;
let store: MailboxStore;
const batch = { envelopes: [{ seq: 1, data: 'A'.repeat(64) }], tombstones: [], ack: 0, high: 1 };
beforeEach(async () => {
  vi.clearAllMocks(); mocks.os = 'ios';
  store = new MailboxStore(new MemoryDatabase(), { unlock: async () => {}, encrypt: async () => '', decrypt: async () => { throw Error(); } });
  await store.initialize(); mocks.read.mockResolvedValue([{ name: '0000000000000001.json', body: JSON.stringify(batch) }]);
  mocks.commit.mockResolvedValue(undefined);
});
it('commits ciphertext to SQLite before removing the shared file, and safely repeats after a crash', async () => {
  mocks.commit.mockImplementationOnce(async () => {
    expect(await store.position(`${computer.machine}:${computer.phone}`)).toBe(1);
    throw Error('killed before cleanup');
  });
  await expect(importInbox(computer, store)).rejects.toThrow('killed');
  await importInbox(computer, store);
  expect(await store.receipts(`${computer.machine}:${computer.phone}`)).toHaveLength(1);
  expect(mocks.commit).toHaveBeenLastCalledWith(computer.machine, computer.phone, 1, ['0000000000000001.json']);
});
it('never removes a batch after full storage, malformed JSON, gaps or conflicting ciphertext', async () => {
  for (const body of ['{', JSON.stringify({ ...batch, envelopes: [{ seq: 2, data: 'A'.repeat(64) }], high: 2 })]) {
    mocks.read.mockResolvedValue([{ name: 'file', body }]);
    await expect(importInbox(computer, store)).rejects.toThrow();
    expect(mocks.commit).not.toHaveBeenCalled();
  }
  mocks.read.mockResolvedValue([{ name: 'file', body: JSON.stringify(batch) }]);
  const save = vi.spyOn(store, 'save').mockRejectedValueOnce(Error('SQLITE_FULL'));
  await expect(importInbox(computer, store)).rejects.toThrow('SQLITE_FULL'); expect(mocks.commit).not.toHaveBeenCalled();
  save.mockRestore(); await importInbox(computer, store); mocks.commit.mockClear();
  mocks.read.mockResolvedValue([{ name: 'file', body: JSON.stringify({ ...batch, envelopes: [{ seq: 1, data: 'B'.repeat(64) }] }) }]);
  await expect(importInbox(computer, store)).rejects.toThrow(); expect(mocks.commit).not.toHaveBeenCalled();
});
it('publishes the app durable position even when no extension ran, and bypasses native storage on Android', async () => {
  mocks.read.mockResolvedValue([]); await store.save(`${computer.machine}:${computer.phone}`, batch);
  await importInbox(computer, store); expect(mocks.commit).toHaveBeenCalledWith(computer.machine, computer.phone, 1, []);
  vi.clearAllMocks(); mocks.os = 'android'; await importInbox(computer, store);
  expect(mocks.read).not.toHaveBeenCalled(); expect(mocks.commit).not.toHaveBeenCalled();
  expect(await sharedSettings.get(computer.machine)).toBeNull(); await sharedSettings.forget(computer.machine);
  expect(mocks.get).not.toHaveBeenCalled(); expect(mocks.forget).not.toHaveBeenCalled();
});
