import { createElement, useEffect } from 'react';
import { act, create, type ReactTestRenderer } from 'react-test-renderer';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { ConversationMessages } from '../src/ui/ConversationMessages';
import { Conversations } from '../src/ui/Conversations';
import type { PartylineController } from '../src/runtime/types';
const mock = vi.hoisted(() => ({ app: null as unknown as PartylineController, push: vi.fn() }));
vi.mock('../src/runtime', () => ({ usePartyline: () => mock.app }));
vi.mock('expo-router', () => ({ useFocusEffect: (callback: () => void) => useEffect(callback, [callback]), router: { push: mock.push } }));
vi.mock('react-native', () => ({ FlatList: ({ data, renderItem, ListFooterComponent }: { data: unknown[]; renderItem: (row: { item: unknown }) => unknown; ListFooterComponent: unknown }) => createElement('List', {}, ...(data.map(item => renderItem({ item })) as never[]), ListFooterComponent as never), View: 'View', Text: 'Text', Pressable: 'Pressable', ScrollView: 'ScrollView',
  Alert: { alert: vi.fn() }, StyleSheet: { create: (s: unknown) => s }, Platform: { select: () => 'monospace' } }));
vi.mock('../src/ui/parts', () => ({ Avatar: 'Avatar', Group: 'Group', List: 'List', Row: 'Row' }));
vi.mock('../src/ui/ChatMarkdown', () => ({ ChatMarkdown: ({ text }: { text: string }) => createElement('Markdown', {}, text) }));
let tree: ReactTestRenderer;
const render = async (list = false) => act(async () => {
  const element = list ? createElement(Conversations) : createElement(ConversationMessages, { computer: 'mac', conversation: 'codex:closed' });
  if (tree) tree.update(element); else tree = create(element);
});
const content = () => JSON.stringify(tree.toJSON());
beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  mock.app = { computers: [{ id: 'mac', name: 'Mac', capabilities: ['mailbox'], connection: 'offline' }], sessions: [], chat: [],
    mailboxes: { mac: { on: true, syncedAt: 1, messages: [
      { key: 'one', sequence: 1, message: { v: 1, conversation: 'codex:closed', id: 'one', rev: 1, at: '2026-12-04', kind: 'user', text: 'my prompt' } },
      { key: 'two', sequence: 2, message: { v: 1, conversation: 'codex:closed', id: 'two', rev: 2, at: '2026-12-04', kind: 'agent', engine: 'codex', text: 'saved reply' } },
      { key: 'gap', sequence: 3, notice: 'Messages 3–4 are unavailable.' },
    ] } }, readConversation: vi.fn(async () => {}), muteConversation: vi.fn(async () => {}), sendText: vi.fn(), sendChat: vi.fn(), openSavedSession: vi.fn(),
  } as unknown as PartylineController;
});
afterEach(async () => { await act(async () => tree?.unmount()); tree = undefined as never; });
it('opens closed saved history immediately offline, shows gaps and sync time, marks read without sending or resuming', async () => {
  await render();
  expect(content()).toContain('saved reply'); expect(content()).toContain('Messages 3–4 are unavailable.'); expect(content()).toContain('Last synced');
  expect(mock.app.readConversation).toHaveBeenCalledWith('mac', 'codex:closed', { one: 1, two: 2 });
  expect(mock.app.sendText).not.toHaveBeenCalled(); expect(mock.app.sendChat).not.toHaveBeenCalled(); expect(mock.app.openSavedSession).not.toHaveBeenCalled();
  const messages = tree.root.findAllByType('Markdown' as never);
  expect(messages[1].parent?.parent?.props.style[1]).toMatchObject({ backgroundColor: expect.any(String) });
  expect(messages[0].parent?.parent?.props.style[1]).toBeFalsy(); expect(tree.root.findAllByType('Avatar' as never)).toHaveLength(1);
});
it('lists closed history with unread counts, navigates by conversation ID and changes mute separately from delivery', async () => {
  await render(true);
  const row = tree.root.findByType('Row' as never);
  expect(row.props.label).toContain('1 unread');
  await act(async () => row.props.onPress());
  expect(mock.push).toHaveBeenCalledWith(expect.objectContaining({ params: { computer: 'mac', conversation: 'codex:closed' } }));
  await render();
  await act(async () => tree.root.findByType('Pressable' as never).props.onPress());
  expect(mock.app.muteConversation).toHaveBeenCalledWith('mac', 'codex:closed', true);
});
it('leaves the legacy conversation list untouched without mailbox support', async () => {
  mock.app.computers = [{ ...mock.app.computers[0], capabilities: [] }]; mock.app.mailboxes = {};
  await render(true); expect(tree.toJSON()).toBeNull();
});
it('shows the incomplete old cache until authoritative history arrives, then replaces it once', async () => {
  mock.app.mailboxes!.mac.messages = [];
  mock.app.mailboxes!.mac.fallback = { version: 1, screens: [{ session: { engine: 'codex', key: 'closed' } as never,
    transcript: { revision: 1, receivedAt: 1, entries: [{ id: 'live-id', role: 'assistant', text: 'saved reply', tools: [] }] } }] };
  await render(); expect(content()).toContain('incomplete, read-only');
  mock.app.mailboxes!.mac.messages = [{ key: 'durable', sequence: 1, message: { v: 1, conversation: 'codex:closed', id: 'native-id', rev: 1, at: '2026-12-04', kind: 'agent', text: 'saved reply' } }];
  await render(); expect(tree.root.findAllByType('Markdown' as never)).toHaveLength(1);
  expect(content()).not.toContain('incomplete, read-only');
});
it('shows the current live session until its first durable history arrives, then renders that reply once', async () => {
  mock.app.mailboxes!.mac.messages = [];
  mock.app.sessions = [{ computerId: 'mac', pane: '%1', engine: 'codex', key: 'closed' } as never];
  mock.app.panes = { 'mac:%1': { transcript: { entries: [{ id: 'live-index', role: 'assistant', text: 'same reply', tools: [] }] } } as never };
  await render(); expect(content()).toContain('Live view');
  mock.app.mailboxes!.mac.messages = [{ key: 'durable', sequence: 1, message: { v: 1, conversation: 'codex:closed', id: 'native-message-id', rev: 1, at: '2026-12-04', kind: 'agent', text: 'same reply' } }];
  await render(); expect(tree.root.findAllByType('Markdown' as never)).toHaveLength(1); expect(content()).not.toContain('Live view');
});
it.each(['live', 'cache'])('bubbles own delivered room messages using %s sender metadata', async source => {
  const own = { computerId: 'mac', id: '7', seq: 7, own: true, text: 'my room message' };
  mock.app.mailboxes!.mac.messages = [{ key: 'room', sequence: 1,
    message: { v: 1, conversation: 'chat', id: '7', rev: 1, at: 'today', kind: 'chat', text: 'my room message' } }];
  if (source === 'live') mock.app.chat = [own as never];
  else mock.app.mailboxes!.mac.fallback = { screens: [], chat: { messages: [own] } } as never;
  await act(async () => { tree = create(createElement(ConversationMessages, { computer: 'mac', conversation: 'chat' })); });
  expect(tree.root.findAllByType('Avatar' as never)).toHaveLength(0);
  expect(tree.root.findByType('Markdown' as never).parent?.parent?.props.style[1]).toMatchObject({ backgroundColor: expect.any(String) });
});
it('retains saved read tracking and mute controls while showing the live session reader', async () => {
  await act(async () => { tree = create(createElement(ConversationMessages, {
    computer: 'mac', conversation: 'codex:closed', liveView: createElement('LiveReader', {}, 'new live reply'),
  })); });
  expect(content()).toContain('new live reply');
  expect(content()).toContain('Messages 3–4 are unavailable.');
  expect(content()).toContain('Mute alerts');
  expect(mock.app.readConversation).toHaveBeenCalledWith('mac', 'codex:closed', { one: 1, two: 2 });
  expect(tree.root.findAllByType('Markdown' as never)).toHaveLength(0);
});
