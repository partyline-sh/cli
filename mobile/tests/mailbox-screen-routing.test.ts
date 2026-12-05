import { createElement } from 'react';
import { act, create, type ReactTestRenderer } from 'react-test-renderer';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { AgentSessionScreen } from '../src/ui/AgentSessionScreen';
import ConversationRoute from '../src/app/conversation/[computer]/[conversation]';
import { ChatScreen } from '../src/ui/ChatScreen';
import type { PartylineController } from '../src/runtime/types';
const mock = vi.hoisted(() => ({ app: null as unknown as PartylineController }));
vi.mock('../src/runtime', () => ({ usePartyline: () => mock.app, paneKey: (c: string, p: string) => `${c}:${p}` }));
vi.mock('../src/ui/ConversationMessages', () => ({ ConversationMessages: ({ liveView, ...props }: { liveView: never }) => createElement('SavedReader', props, liveView) }));
vi.mock('../src/ui/Messages', () => ({ Messages: 'LiveReader' }));
vi.mock('../src/ui/Composer', () => ({ Composer: 'Composer' }));
vi.mock('../src/ui/parts', () => ({ Avatar: 'Avatar', Empty: 'Empty', LargeTitle: 'LargeTitle' }));
vi.mock('../src/ui/ChatActivity', () => ({ ChatActivity: 'ChatActivity' }));
vi.mock('../src/ui/ChatMarkdown', () => ({ ChatMarkdown: 'Markdown' }));
vi.mock('../src/ui/useKeyboardVisible', () => ({ useKeyboardVisible: () => false }));
vi.mock('../src/ui/motion', () => ({ MotionGate: ({ children }: { children: unknown }) => children }));
vi.mock('../src/ui/Signal', () => ({ Signal: 'Signal' }));
vi.mock('expo-router', () => ({ router: {}, useLocalSearchParams: () => ({ computer: 'mac', conversation: 'codex:native' }) }));
vi.mock('react-native-safe-area-context', () => ({ SafeAreaView: 'SafeAreaView' }));
vi.mock('react-native', () => ({ View: 'View', Text: 'Text', Pressable: 'Pressable', ScrollView: 'ScrollView', KeyboardAvoidingView: 'KeyboardAvoidingView',
  Platform: { OS: 'ios', select: () => 'monospace' }, StyleSheet: { create: (s: unknown) => s } }));
let tree: ReactTestRenderer;
const render = async (chat = false) => act(async () => {
  const element = chat ? createElement(ChatScreen) : createElement(AgentSessionScreen, { computer: 'mac', pane: '%1' });
  if (tree) tree.update(element); else tree = create(element);
});
beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  mock.app = { computers: [{ id: 'mac', name: 'Mac', connection: 'connected', capabilities: ['mailbox'] }],
    sessions: [{ computerId: 'mac', pane: '%1', key: 'native', engine: 'codex', title: 'Session', state: 'idle' }],
    chat: [{ computerId: 'mac', id: '7', seq: 7, own: false, name: 'codex', at: '2026-12-04', text: 'reply' }], deliveries: [], panes: {},
  } as unknown as PartylineController;
});
afterEach(async () => { await act(async () => tree?.unmount()); tree = undefined as never; });
it('uses the saved native conversation for a supported session, with the existing composer', async () => {
  await render(); expect(tree.root.findByType('SavedReader' as never).props).toMatchObject({ computer: 'mac', conversation: 'codex:native' });
  expect(tree.root.findAllByType('LiveReader' as never)).toHaveLength(0);
  expect(tree.root.findByType('Composer' as never).props.pane).toBe('%1');
});
it('keeps old Macs on the existing session and chat paths', async () => {
  mock.app.computers = [{ ...mock.app.computers[0], capabilities: [] }];
  await render(); expect(tree.root.findAllByType('LiveReader' as never)).toHaveLength(1); expect(tree.root.findAllByType('SavedReader' as never)).toHaveLength(0);
  await render(true); expect(tree.root.findAllByType('SavedReader' as never)).toHaveLength(0); expect(tree.root.findAllByType('Markdown' as never)).toHaveLength(1);
});
it('uses saved chat for mailbox computers without rendering a duplicate live list', async () => {
  await render(true); expect(tree.root.findByType('SavedReader' as never).props.conversation).toBe('chat');
  expect(tree.root.findAllByType('Markdown' as never)).toHaveLength(0);
});

it('keeps newer live replies, working state and history paging visible while saved rows exist', async () => {
  mock.app.sessions[0].state = 'working';
  mock.app.mailboxes = { mac: { on: true, messages: [{ key: 'saved', sequence: 1,
    message: { v: 1, conversation: 'codex:native', id: 'native-id', rev: 1, at: 'today', kind: 'agent', text: 'older saved reply' } }] } };
  mock.app.panes = { 'mac:%1': { computerId: 'mac', pane: '%1', stale: false, transcriptSupported: true, olderError: 'page failed',
    transcript: { conversation: 'native', revision: 2, receivedAt: 1, entries: [
      { index: 5, id: 'native:5', role: 'assistant', text: 'older live reply', tools: [] },
      { index: 6, id: 'native:6', role: 'assistant', text: 'new live reply', tools: [] },
    ] } } };
  mock.app.loadOlder = vi.fn();
  await render();
  const reader = tree.root.findByType('LiveReader' as never);
  expect(reader.props.entries.map((e: { text: string }) => e.text)).toContain('new live reply');
  expect(reader.props).toMatchObject({ working: 'codex', olderError: 'page failed' });
  reader.props.loadOlder(); expect(mock.app.loadOlder).toHaveBeenCalledWith('mac', '%1');
  expect(tree.root.findAllByType('SavedReader' as never)).toHaveLength(1);
  mock.app.computers[0].connection = 'offline';
  await render(); expect(tree.root.findAllByType('LiveReader' as never)).toHaveLength(0);
  expect(tree.root.findByType('SavedReader' as never).props.working).toBeUndefined();
});
it('keeps working and empty state while a mailbox session is waiting for its live transcript', async () => {
  mock.app.sessions[0].state = 'working';
  await render();
  expect(tree.root.findByType('SavedReader' as never).props).toMatchObject({ working: 'codex', emptyLabel: 'Waiting for the conversation…' });
});
it('opens an active saved conversation with the session controls and delivery feedback', async () => {
  await act(async () => { tree = create(createElement(ConversationRoute)); });
  expect(tree.root.findByType('Composer' as never).props.deliveryLabel).toBeTypeOf('function');
  mock.app.refreshSession = vi.fn();
  mock.app.panes = { 'mac:%1': { computerId: 'mac', pane: '%1', stale: false, transcriptSupported: true, refreshError: 'retry refresh' } };
  await act(async () => tree.update(createElement(ConversationRoute)));
  expect(tree.root.findByProps({ accessibilityLabel: 'Refresh session output' })).toBeDefined();
});
