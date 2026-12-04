import { createElement } from 'react';
import { act, create, type ReactTestRenderer } from 'react-test-renderer';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { SavedMessages } from '../src/ui/SavedMessages';
import type { MailboxState } from '../src/runtime/mailbox/controller';
const fixture = vi.hoisted(() => ({ computers: [{ id: 'mac', capabilities: ['mailbox'] }],
  mailboxes: {} as Record<string, MailboxState>, setMessageDelivery: vi.fn() }));
vi.mock('../src/runtime', () => ({ usePartyline: () => fixture }));
vi.mock('react-native', () => ({ Pressable: 'Pressable', Text: 'Text', View: 'View',
  Platform: { select: () => 'monospace' }, Alert: { alert: vi.fn() } }));
let rendered: ReactTestRenderer;
const render = () => act(async () => { rendered = create(createElement(SavedMessages, { machine: 'mac' })); });
const content = () => JSON.stringify(rendered.toJSON());
const button = (label: string) => rendered.root.findAllByType('Pressable' as never).find(node =>
  node.findAllByType('Text' as never).map(child => child.props.children).flat().join('').includes(label))!;
beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  fixture.computers[0].capabilities = ['mailbox']; fixture.setMessageDelivery.mockResolvedValue(undefined);
  fixture.mailboxes = { mac: { on: true, messages: [
    { key: 'lost', sequence: 1, notice: 'Messages 1–3 are unavailable.' },
    { key: 'gap', sequence: 4, message: { v: 1, conversation: 'closed session', id: 'gap', rev: 0, at: 'today', kind: 'gap', text: 'Expired at source' } },
    { key: 'saved', sequence: 5, message: { v: 1, conversation: 'closed session', id: 'saved', rev: 0, at: 'today', kind: 'agent', text: 'Offline saved text' } },
  ], fallback: { version: 1, screens: [], chat: { receivedAt: 1, messages: [] } } } };
});
afterEach(async () => { await act(async () => rendered?.unmount()); });
it('shows saved text, tombstones and message gaps without a live session, and labels fallback', async () => {
  await render(); await act(async () => button('Show saved').props.onPress());
  expect(content()).toContain('Messages 1–3 are unavailable.'); expect(content()).toContain('Message unavailable. Expired at source');
  expect(content()).toContain('Offline saved text'); expect(content()).toContain('read-only. This does not confirm delivery.');
});
it('shows full-storage errors and makes delivery opt-in', async () => {
  fixture.mailboxes.mac = { on: false, messages: [], error: 'Phone storage is full.' };
  await render(); expect(content()).toContain('Phone storage is full.');
  await act(async () => button('Turn on').props.onPress()); expect(fixture.setMessageDelivery).toHaveBeenCalledWith('mac', true);
});
it('does not offer delivery controls without the negotiated capability', async () => {
  fixture.computers[0].capabilities = []; fixture.mailboxes = {};
  await render(); expect(rendered.toJSON()).toBeNull();
});
