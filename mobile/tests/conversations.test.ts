import { expect, it } from 'vitest';
import { conversationRows, conversations, sessionConversation } from '../src/runtime/mailbox/conversations';
import type { PartylineState, Session } from '../src/runtime/types';
import { savedMessages } from '../src/runtime/mailbox/view';
import type { Message } from '../src/runtime/mailbox/message';
const message = (conversation: string, id: string, rev = 1): Message => ({ v: 1, conversation, id, rev, kind: 'agent', text: 'reply', at: '2026-12-04T01:00:00Z' });
it('sorts closed conversations across computers by activity, keeps identities separate and reads revisions independently', () => {
  const app = { computers: [{ id: 'a', name: 'A', capabilities: ['mailbox'] }, { id: 'b', name: 'B', capabilities: ['mailbox'] }, { id: 'old', capabilities: [] }], sessions: [], mailboxes: {
    a: { messages: savedMessages([{ seq: 1, end: 1, messages: [message('codex:closed', 'one')] }]), preferences: { 'codex:closed': { read: { one: 1 } } } },
    b: { messages: savedMessages([{ seq: 1, end: 1, messages: [{ ...message('codex:closed', 'one', 2), at: '2026-12-04T02:00:00Z' }] }, { seq: 2, end: 3, messages: null, unavailable: true }]) },
  } } as unknown as PartylineState;
  expect(conversations(app).map(row => [row.machine, row.id, row.unread])).toEqual([['b', 'codex:closed', 1], ['a', 'codex:closed', 0]]);
  expect(conversationRows(app, 'b', 'codex:closed').at(-1)?.notice).toContain('2–3');
});
it('keeps a repeated or edited message once and does not attach a launcher or adopted process key to saved history', () => {
  const m = message('claude:closed', 'uuid');
  const rows = savedMessages([{ seq: 1, end: 1, messages: [m] }, { seq: 2, end: 2, messages: [m, { ...m, rev: 2, text: 'edited' }] }]);
  expect(rows).toHaveLength(1); expect(rows[0].message?.text).toBe('edited');
  expect(sessionConversation({ engine: 'claude', key: 'native' } as Session)).toBe('claude:native');
  expect(sessionConversation({ engine: 'claude', key: 'new-launcher' } as Session)).toBeUndefined();
  expect(sessionConversation({ engine: 'codex', key: 'shell', detected: true } as Session)).toBeUndefined();
});
it('replaces a live room message by its durable ID exactly once, including edited text', () => {
  const app = { chat: [{ computerId: 'mac', seq: 7, text: 'live', own: true, at: '2026-12-04' }], mailboxes: { mac: { messages: [] } } } as unknown as PartylineState;
  expect(conversationRows(app, 'mac', 'chat')).toHaveLength(1);
  app.mailboxes!.mac.messages = savedMessages([{ seq: 1, end: 1, messages: [{ ...message('chat', '7'), kind: 'chat', text: 'edited' }] }]);
  expect(conversationRows(app, 'mac', 'chat')).toHaveLength(1);
  expect(conversationRows(app, 'mac', 'chat')[0].message?.text).toBe('edited');
});
it('makes previously enabled saved history available after an offline app restart without restoring live authority', () => {
  const app = { computers: [{ id: 'mac', name: 'Mac', connection: 'offline', capabilities: [] }], sessions: [], mailboxes: { mac: { messages: savedMessages([{ seq: 1, end: 1, messages: [message('codex:closed', 'one')] }]) } } } as unknown as PartylineState;
  expect(conversations(app)).toHaveLength(1);
  app.computers = [{ ...app.computers[0], connection: 'connected' }];
  expect(conversations(app)).toHaveLength(0);
});
it.each(['live', 'cache'])('does not count own delivered room messages as unread with %s sender metadata', source => {
  const app = { computers: [{ id: 'mac', capabilities: ['mailbox'] }], sessions: [], chat: [], mailboxes: { mac: {
    messages: savedMessages([{ seq: 1, end: 1, messages: [{ ...message('chat', '7'), kind: 'chat' }] }]),
  } } } as unknown as PartylineState;
  const own = { computerId: 'mac', id: '7', seq: 7, own: true, text: 'my message' };
  if (source === 'live') app.chat = [own as never];
  else app.mailboxes!.mac.fallback = { screens: [], chat: { messages: [own] } } as never;
  expect(conversations(app)[0].unread).toBe(0);
  expect(conversationRows(app, 'mac', 'chat')).toHaveLength(1);
});
