import { createElement } from 'react';
import { act, create, type ReactTestRenderer } from 'react-test-renderer';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { SessionsScreen } from '../src/ui/SessionsScreen';
import type { PartylineController } from '../src/runtime/types';
const mock = vi.hoisted(() => ({ app: null as unknown as PartylineController, push: vi.fn() }));
vi.mock('../src/runtime', () => ({ usePartyline: () => mock.app }));
vi.mock('expo-router', () => ({ router: { push: mock.push } }));
vi.mock('react-native-safe-area-context', () => ({ SafeAreaView: 'SafeAreaView' }));
vi.mock('react-native', () => ({ View: 'View', Text: 'Text', Pressable: 'Pressable', ScrollView: 'ScrollView', StyleSheet: { create: (s: unknown) => s }, Platform: { select: () => 'monospace' } }));
vi.mock('../src/preview/config', () => ({ storePreview: false }));
vi.mock('../src/ui/parts', () => ({ Avatar: 'Avatar', Banner: 'Banner', Empty: 'Empty', Group: 'Group', LargeTitle: 'LargeTitle', List: 'List', Row: ({ right, ...props }: { right: never }) => createElement('Row', props, right), StatePill: 'StatePill' }));
vi.mock('../src/ui/SavedSessionBrowser', () => ({ SavedSessionBrowser: 'SavedSessionBrowser' }));
vi.mock('../src/ui/CloseSessionButton', () => ({ CloseSessionButton: 'CloseSessionButton' }));
vi.mock('../src/ui/NewTerminalRow', () => ({ NewTerminalRow: 'NewTerminalRow' }));
vi.mock('../src/ui/ConnectionSignal', () => ({ ConnectionSignal: 'ConnectionSignal' }));
let tree: ReactTestRenderer;
beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  mock.app = { computers: [{ id: 'mac', name: 'Mac', connection: 'connected', capabilities: ['mailbox', 'session_manager'] }],
    sessions: [{ id: 'one', computerId: 'mac', pane: '%1', engine: 'codex', key: 'native', title: 'Needs answer', state: 'waiting' }],
    chat: [], mailboxes: { mac: { on: false, messages: [] } },
  } as unknown as PartylineController;
});
afterEach(async () => { await act(async () => tree?.unmount()); });
it('keeps a mailbox native session highlighted as waiting and opens its session controls', async () => {
  await act(async () => { tree = create(createElement(SessionsScreen)); });
  expect(tree.root.findAllByType('Group' as never).some(group => group.props.title === 'Waiting on you')).toBe(true);
  const row = tree.root.findAllByType('Row' as never).find(row => row.props.label.includes('waiting on you'))!;
  expect(row).toBeDefined(); expect(tree.root.findByType('StatePill' as never).props.state).toBe('waiting');
  expect(tree.root.findByType('CloseSessionButton' as never).props.session.key).toBe('native');
  row.props.onPress(); expect(mock.push).toHaveBeenCalledWith(expect.objectContaining({ pathname: '/session/[computer]/[pane]' }));
});
it.each([false, true])('keeps the old history browser on a mailbox computer with delivery on=%s', async on => {
  mock.app.mailboxes!.mac.on = on;
  await act(async () => { tree = create(createElement(SessionsScreen)); });
  expect(tree.root.findByType('SavedSessionBrowser' as never).props.computer.id).toBe('mac');
});
