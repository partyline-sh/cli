import { expect, it, vi } from 'vitest';
import { PartylineClient } from '../src/runtime/client';
import type { InnerMessage, PhoneSession } from '../src/runtime/protocol/session';
import type { PairedComputer, Storage } from '../src/runtime/storage';
const saved = { machine: 'a'.repeat(32), phone: 'b'.repeat(32), relay: 'https://relay.test', name: 'mac', pairedAt: 1 } as PairedComputer;
it('wires startup, foreground, reconnect, results and unpair deletion without changing drafts or pairing', async () => {
  const events: string[] = [];
  let receive!: (message: InnerMessage) => void;
  const send = vi.fn();
  class Session {
    constructor(_saved: PairedComputer, callback: typeof receive) { receive = callback; }
    connect() {} subscribe() {} unsubscribe() {} close() {} send = send;
  }
  const storage: Storage = { loadComputers: async () => [saved], loadState: async () => ({ drafts: { 'other:pane': 'kept' } }),
    saveComputer: vi.fn(async () => {}), saveState: async () => {}, forgetComputer: async () => { events.push('pairing deleted'); } };
  const mailbox = { start: vi.fn(async () => {}), foreground: vi.fn(), connected: vi.fn(async () => {}),
    read: vi.fn(async () => {}), mute: vi.fn(async () => {}), result: vi.fn(() => false), set: vi.fn(async () => {}), dispose: vi.fn(), forget: vi.fn(async () => { events.push('messages deleted'); }) };
  const client = new PartylineClient(storage, Session as unknown as typeof PhoneSession);
  client.attachMailbox(mailbox);
  await client.start(); expect(mailbox.start).toHaveBeenCalledWith([saved]);
  receive({ type: 'hello', data: { capabilities: ['mailbox'] } });
  expect(mailbox.connected).toHaveBeenCalledWith(expect.objectContaining({ machine: saved.machine }), ['mailbox']);
  await client.actions.setMessageDelivery?.(saved.machine, true); expect(mailbox.set).toHaveBeenCalledWith(saved.machine, true);
  client.sendMailbox(saved.machine, { type: 'delivery_set', id: 'request' });
  expect(send).toHaveBeenCalledWith([{ type: 'delivery_set', id: 'request' }]);
  client.mailboxChanged(saved.machine, { on: true, messages: [] });
  expect(client.snapshot().mailboxes?.[saved.machine].on).toBe(true);
  client.foreground(false); client.foreground(true);
  expect(mailbox.foreground.mock.calls).toEqual([[false], [true]]);
  receive({ type: 'hello', data: { capabilities: ['mailbox'] } });
  expect(mailbox.connected).toHaveBeenCalledTimes(2);
  expect(client.snapshot().drafts['other:pane']).toBe('kept');
  await client.actions.forgetComputer(saved.machine);
  expect(events).toEqual(['messages deleted', 'pairing deleted']); expect(client.snapshot().mailboxes).toEqual({});
  client.dispose(); expect(mailbox.dispose).toHaveBeenCalled();
});
