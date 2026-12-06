import { beforeEach, expect, it, vi } from 'vitest';
import type { NotificationTaskPayload } from 'expo-notifications';
import { backgroundDeliveryTask, receiveBackgroundDelivery, registerBackgroundDelivery } from '../src/runtime/mailbox/background';
import { MailboxStore } from '../src/runtime/mailbox/store';
import { mailboxWork } from '../src/runtime/mailbox/work';
import { MemoryDatabase } from './mailbox-fake';
const mock = vi.hoisted(() => ({ task: undefined as undefined | ((event: { data: NotificationTaskPayload; error?: object }) => Promise<void>), os: 'android', define: vi.fn(), register: vi.fn(), alert: vi.fn(),
  ids: vi.fn(), load: vi.fn(), open: vi.fn(), transport: vi.fn(), list: vi.fn(), ack: vi.fn() }));
vi.mock('react-native', () => ({ Platform: { get OS() { return mock.os; } } }));
vi.mock('expo-task-manager', () => ({ defineTask: (name: string, task: typeof mock.task) => { mock.define(name); mock.task = task; } }));
vi.mock('expo-notifications', () => ({ registerTaskAsync: mock.register, scheduleNotificationAsync: mock.alert }));
vi.mock('../src/runtime/mailbox/background-settings', () => ({ backgroundMachines: { load: mock.ids } }));
vi.mock('../src/runtime/mailbox/device', () => ({ deliverySettings: { load: mock.load }, deviceMailbox: mock.open, mailboxTransport: mock.transport }));
const machine = 'a'.repeat(32), phone = 'b'.repeat(32), scope = `${machine}:${phone}`;
const setting = { on: true, token: 'c'.repeat(64), phone, relay: 'https://relay.test' };
const hint = { notification: null, data: { body: '{"partyline":"activity"}', dataString: '{"partyline":"activity"}' } } as NotificationTaskPayload;
const batch = { envelopes: [{ seq: 1, data: Buffer.alloc(48, 7).toString('base64') }], tombstones: [], ack: 0, high: 1 };
let db: MemoryDatabase, store: MailboxStore;
const cipher = { unlock: vi.fn(), encrypt: vi.fn(), decrypt: vi.fn() };
beforeEach(async () => {
  vi.clearAllMocks(); mock.os = 'android'; db = new MemoryDatabase(); store = new MailboxStore(db, cipher);
  await store.initialize(); mock.ids.mockResolvedValue([machine]); mock.load.mockResolvedValue(setting);
  mock.open.mockResolvedValue(store); mock.transport.mockReturnValue({ list: mock.list, ack: mock.ack });
  mock.list.mockResolvedValue(structuredClone(batch)); mock.ack.mockResolvedValue(undefined); mock.alert.mockResolvedValue('id');
});
it('defines at module scope, registers on Android only and ignores task errors', async () => {
  expect(mock.task).toBeTypeOf('function');
  await mock.task!({ data: hint, error: { message: 'private native error' } });
  expect(mock.ids).not.toHaveBeenCalled();
  expect(backgroundDeliveryTask).toBe('partyline-mailbox-delivery-v1');
  await registerBackgroundDelivery(); expect(mock.register).toHaveBeenCalledExactlyOnceWith(backgroundDeliveryTask);
  mock.os = 'ios'; await registerBackgroundDelivery(); expect(mock.register).toHaveBeenCalledTimes(1);
});
it('commits ciphertext and position before ack without loading any decryption key', async () => {
  mock.ack.mockImplementation(async (seq: number) => {
    expect(seq).toBe(1); expect(await store.position(scope)).toBe(1);
    expect((await store.receipts(scope))[0]).toMatchObject({ data: batch.envelopes[0].data, opened: null });
  });
  await receiveBackgroundDelivery(hint);
  expect(mock.transport).toHaveBeenCalledWith({ machine, phone, relay: setting.relay }, setting.token);
  expect(mock.alert).toHaveBeenCalledExactlyOnceWith({ identifier: 'partyline-activity',
    content: { title: 'Partyline', body: 'New activity is available.', sound: 'default' }, trigger: { channelId: 'partyline-activity' } });
  expect(mock.alert.mock.invocationCallOrder[0]).toBeLessThan(mock.list.mock.invocationCallOrder[0]);
  for (const fn of Object.values(cipher)) expect(fn).not.toHaveBeenCalled();
});
it('never acks a failed commit; a repeat saves once and retries a lost ack', async () => {
  db.failAt = 2; await receiveBackgroundDelivery(hint);
  expect(mock.ack).not.toHaveBeenCalled(); expect(await store.position(scope)).toBe(0);
  db.failAt = 0; mock.ack.mockRejectedValueOnce(Error('offline'));
  await receiveBackgroundDelivery(hint); await receiveBackgroundDelivery(hint);
  expect(mock.ack).toHaveBeenCalledTimes(2); expect(await store.receipts(scope)).toHaveLength(1);
});
it('ignores payload addresses, local alerts, taps, malformed hints and non-Android events', async () => {
  for (const data of [{ ...hint, notification: {} }, { ...hint, actionIdentifier: 'tap' },
    { ...hint, data: { dataString: 'broken' } }, { ...hint, data: { dataString: '{"relay":"https://evil.test"}' } }]) {
    await receiveBackgroundDelivery(data as NotificationTaskPayload);
  }
  mock.os = 'ios'; await receiveBackgroundDelivery(hint);
  expect(mock.ids).not.toHaveBeenCalled(); expect(mock.transport).not.toHaveBeenCalled(); expect(mock.alert).not.toHaveBeenCalled();
});
it('does nothing without opt-in or after disable/unpair, including old installations', async () => {
  mock.ids.mockResolvedValue([]); await receiveBackgroundDelivery(hint);
  mock.ids.mockResolvedValue([machine]);
  for (const value of [undefined, { ...setting, on: false }, { ...setting, phone: '' }]) {
    mock.load.mockResolvedValue(value); await receiveBackgroundDelivery(hint);
  }
  expect(mock.open).not.toHaveBeenCalled(); expect(mock.transport).not.toHaveBeenCalled(); expect(mock.alert).not.toHaveBeenCalled();
});
it('isolates a failed mailbox so another computer still saves and acks', async () => {
  const other = 'd'.repeat(32); mock.ids.mockResolvedValue([machine, other]);
  mock.load.mockRejectedValueOnce(Error('damaged private setting'));
  await receiveBackgroundDelivery(hint);
  expect(await store.position(`${other}:${phone}`)).toBe(1); expect(mock.ack).toHaveBeenCalledWith(1);
});
it('serializes wake-ups with foreground work and rechecks settings after unpair', async () => {
  let release!: () => void;
  const foreground = mailboxWork(machine, () => new Promise<void>(resolve => { release = resolve; }));
  await vi.waitFor(() => expect(release).toBeTypeOf('function'));
  const background = receiveBackgroundDelivery(hint);
  await Promise.resolve(); expect(mock.open).not.toHaveBeenCalled();
  mock.load.mockResolvedValue(undefined); release(); await foreground; await background;
  expect(mock.open).not.toHaveBeenCalled();
  mock.load.mockResolvedValue(setting);
  await Promise.all([receiveBackgroundDelivery(hint), receiveBackgroundDelivery(hint)]);
  expect(await store.receipts(scope)).toHaveLength(1);
});

it('never logs raw failures and still syncs if local alert display fails', async () => {
  const logs = [vi.spyOn(console, 'log'), vi.spyOn(console, 'warn'), vi.spyOn(console, 'error')];
  try {
    mock.alert.mockRejectedValue(Error('private token')); await receiveBackgroundDelivery(hint);
    expect(await store.position(scope)).toBe(1);
    mock.list.mockRejectedValue(Error('private token')); await receiveBackgroundDelivery(hint);
    for (const log of logs) expect(log).not.toHaveBeenCalled();
  } finally { for (const log of logs) log.mockRestore(); }
});
