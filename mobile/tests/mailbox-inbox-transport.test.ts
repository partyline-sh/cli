import { beforeEach, expect, it, vi } from 'vitest';
import { inboxTransport } from '../src/runtime/mailbox/inbox-transport';
import { MailboxSync } from '../src/runtime/mailbox/sync';
import { MailboxStore } from '../src/runtime/mailbox/store';
import { MemoryDatabase } from './mailbox-fake';
import type { PairedComputer } from '../src/runtime/storage';
const mocks = vi.hoisted(() => ({ list: vi.fn(), ack: vi.fn(), import: vi.fn() }));
vi.mock('../src/runtime/mailbox/device', () => ({ mailboxTransport: () => ({ list: mocks.list, ack: mocks.ack }) }));
vi.mock('../src/runtime/mailbox/inbox', () => ({ importInbox: mocks.import }));
const computer = { machine: 'a'.repeat(32), phone: 'b'.repeat(32) } as PairedComputer;
const scope = `${computer.machine}:${computer.phone}`;
let store: MailboxStore;
const batch = { envelopes: [{ seq: 1, data: 'A'.repeat(64) }], tombstones: [], ack: 0, high: 1 };
beforeEach(async () => {
  vi.clearAllMocks(); mocks.import.mockResolvedValue(undefined);
  store = new MailboxStore(new MemoryDatabase(), { unlock: async () => {}, encrypt: async () => '', decrypt: async () => { throw Error(); } });
  await store.initialize();
});
it('imports extension receipts before trusting a relay ack that advances while list is in flight', async () => {
  let disk = false;
  mocks.list.mockImplementation(async () => { disk = true; return { envelopes: [], tombstones: [], ack: 1, high: 1 }; });
  mocks.import.mockImplementation(async () => { if (disk) await store.save(scope, batch); });
  await new MailboxSync(scope, store, inboxTransport(computer, 'mailbox-only', store)).run();
  expect(await store.position(scope)).toBe(1); expect(mocks.ack).not.toHaveBeenCalled();
});
it('publishes committed SQLite receipts to the extension before foreground acknowledgement', async () => {
  mocks.list.mockResolvedValue(batch);
  mocks.import.mockImplementation(async () => {
    if (await store.position(scope) === 1) expect(mocks.ack).not.toHaveBeenCalled();
  });
  await new MailboxSync(scope, store, inboxTransport(computer, 'mailbox-only', store)).run();
  expect(mocks.ack).toHaveBeenCalledWith(1);
  expect(mocks.import.mock.invocationCallOrder.at(-1)).toBeLessThan(mocks.ack.mock.invocationCallOrder[0]);
});
