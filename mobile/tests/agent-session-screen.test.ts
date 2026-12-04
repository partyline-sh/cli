import { createElement } from 'react';
import { act, create, type ReactTestRenderer } from 'react-test-renderer';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { AgentSessionScreen } from '../src/ui/AgentSessionScreen';
import type { Delivery, PaneSnapshot, Session } from '../src/runtime/types';
const fixture = vi.hoisted(() => ({ app: {
  sessions: [] as Session[], computers: [{ id: 'mac', name: 'Mac', connection: 'connected' }], panes: {} as Record<string, PaneSnapshot>,
  deliveries: [] as Delivery[], sessionView: 'messages' as 'messages' | 'terminal', selectView: vi.fn(), refreshSession: vi.fn(),
} }));
vi.mock('../src/runtime', () => ({ usePartyline: () => fixture.app, paneKey: (a: string, b: string) => `${a}:${b}` }));
vi.mock('expo-router', () => ({ router: {} }));
vi.mock('../src/ui/motion', () => ({ MotionGate: ({ children }: { children: unknown }) => children }));
vi.mock('react-native-safe-area-context', () => ({ SafeAreaView: 'SafeAreaView' }));
vi.mock('../src/ui/Signal', () => ({ Signal: 'Signal' }));
vi.mock('../src/ui/Composer', () => ({ Composer: 'Composer' }));
vi.mock('../src/ui/Messages', () => ({ Messages: 'Messages' }));
vi.mock('../src/ui/Terminal', () => ({ Terminal: 'Terminal', terminalSizes: 4 }));
vi.mock('../src/ui/parts', () => ({ Empty: 'Empty' }));
vi.mock('react-native', () => ({ KeyboardAvoidingView: 'KeyboardAvoidingView', Pressable: 'Pressable', Text: 'Text', View: 'View', StyleSheet: { create: (s: unknown) => s }, Platform: { OS: 'ios', select: () => 'monospace' } }));
let tree: ReactTestRenderer;
const render = async () => act(async () => {
  const element = createElement(AgentSessionScreen, { computer: 'mac', pane: '%1' });
  if (tree) tree.update(element); else tree = create(element);
});
beforeEach(() => { Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true }); fixture.app.selectView.mockReset(); fixture.app.sessionView = 'messages'; fixture.app.deliveries = []; });
afterEach(async () => { await act(async () => tree?.unmount()); tree = undefined as never; });

it.each(['claude', 'codex', 'gemini', 'opencode', 'goose', 'antigravity', 'llm', 'prime-agent'])('opens %s in chat while waiting for replies', async engine => {
  fixture.app.sessions = [{ id: 'one', computerId: 'mac', pane: '%1', engine, title: 'Project', state: 'working' }];
  fixture.app.panes = { 'mac:%1': { computerId: 'mac', pane: '%1', stale: false, transcriptSupported: false,
    terminal: { ansi: 'raw screen', columns: 80, rows: 24, receivedAt: 1 } } };
  await render();
  expect(tree.root.findAllByType('Terminal' as never)).toHaveLength(0);
  expect(tree.root.findByType('Messages' as never).props).toMatchObject({ entries: [], working: engine });
  expect(tree.root.findByType('Composer' as never).props.conversation).toBe(true);
});

it('keeps the saved chat visible during refresh and after a timeout', async () => {
  const reply = { id: 'one', role: 'assistant' as const, text: 'Previous reply', tools: [] };
  fixture.app.sessions = [{ id: 'one', computerId: 'mac', pane: '%1', engine: 'codex', title: 'Project', state: 'idle', cached: true }];
  fixture.app.panes = { 'mac:%1': { computerId: 'mac', pane: '%1', stale: true, cached: true, transcriptSupported: true,
    transcript: { entries: [reply], revision: 10, receivedAt: Date.now() - 5000 } } };
  await render();
  expect(tree.root.findByType('Messages' as never).props.entries).toEqual([reply]);
  expect(JSON.stringify(tree.toJSON())).toContain('syncing');
  fixture.app.panes['mac:%1'].refreshError = 'Refresh delayed';
  await render();
  expect(JSON.stringify(tree.toJSON())).toContain('Refresh delayed');
  await act(async () => tree.root.findByProps({ accessibilityLabel: 'Refresh session output' }).props.onPress());
  expect(fixture.app.refreshSession).toHaveBeenCalledWith('mac', '%1');
});
