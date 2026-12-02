import { createElement } from 'react';
import { act, create, type ReactTestRenderer } from 'react-test-renderer';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { LoopConfirmation, LoopDetail } from '../src/runtime/types';
import { FullLoopDetails } from '../src/ui/FullLoopDetails';
vi.mock('../src/ui/Signal', () => ({ Signal: 'Signal' }));
vi.mock('../src/ui/ConnectionSignal', () => ({ ConnectionSignal: 'ConnectionSignal' }));
vi.mock('../src/ui/LoopProgress', () => ({ LoopProgress: 'LoopProgress' }));

const fixture = vi.hoisted(() => ({
  computers: [{ id: 'mac', connection: 'connected', capabilities: ['loop_controls'] }],
  deliveries: [], readLoop: vi.fn(), prepareLoopAction: vi.fn(), confirmLoopAction: vi.fn(),
  retryDelivery: vi.fn(), acknowledgeDelivery: vi.fn(),
}));
vi.mock('../src/runtime', () => ({ usePartyline: () => fixture }));
vi.mock('react-native', () => ({
  Pressable: 'Pressable', TextInput: 'TextInput', Text: 'Text', View: 'View',
  StyleSheet: { create: (s: unknown) => s }, Platform: { select: () => 'monospace' },
  Alert: { alert: vi.fn() }, Linking: { openURL: vi.fn() },
}));
const detail: LoopDetail = {
  id: 'abcdef', title: 'Import fixes', state: 'awaiting_approval', revision: 3,
  brief: 'The complete acceptance criteria and verification plan.',
  history: 'Round 2: actual output and every finding.', dispute: {},
  actions: ['approve', 'reject', 'stop', 'delete'], deleteTarget: 'batch ffffff (3 steps)', pr: '',
};
let rendered: ReactTestRenderer | undefined;
const render = async () => act(async () => {
  const element = createElement(FullLoopDetails, { computer: 'mac', id: 'abcdef' });
  if (rendered) rendered.update(element); else rendered = create(element);
});
const content = () => JSON.stringify(rendered!.toJSON());
const button = (text: string) => rendered!.root.findAllByType('Pressable' as never).find(node => node.findAllByType('Text' as never).map(child => Array.isArray(child.props.children) ? child.props.children.join('') : String(child.props.children)).join('').includes(text))!;
beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  fixture.computers[0].connection = 'connected'; fixture.deliveries = [];
  fixture.readLoop.mockReset().mockResolvedValue(detail);
  fixture.prepareLoopAction.mockReset().mockImplementation(async (_computer, _id, action) => ({ token: 'one-use', code: '4321', revision: 3, action, detail } satisfies LoopConfirmation));
  fixture.confirmLoopAction.mockReset().mockResolvedValue({ id: 'decision', status: 'waiting' });
});
afterEach(async () => { await act(async () => rendered?.unmount()); rendered = undefined; });

it('reads full detail and requires both typed challenge and rejection note', async () => {
  await render();
  expect(fixture.readLoop).toHaveBeenCalledWith('mac', 'abcdef');
  expect(content()).toContain(detail.brief); expect(content()).toContain(detail.history);
  await act(async () => button('Request changes').props.onPress());
  expect(fixture.prepareLoopAction).toHaveBeenCalledWith('mac', 'abcdef', 'reject');
  expect(content()).toContain('4321');
  expect(button('Confirm request changes').props.disabled).toBe(true);
  const input = (label: string) => rendered!.root.findAllByType('TextInput' as never).find(node => node.props.accessibilityLabel === label)!;
  await act(async () => input('Four digit confirmation code').props.onChangeText('4321'));
  expect(button('Confirm request changes').props.disabled).toBe(true);
  await act(async () => input('Reason for requesting changes').props.onChangeText('Reduce scope'));
  expect(button('Confirm request changes').props.disabled).toBe(false);
  await act(async () => button('Confirm request changes').props.onPress());
  expect(fixture.confirmLoopAction).toHaveBeenCalledWith('mac', 'abcdef', expect.objectContaining({ token: 'one-use', revision: 3, action: 'reject' }), '4321', 'Reduce scope');
});
it('names the whole batch before deletion and disables it while disconnected', async () => {
  await render();
  await act(async () => button('Delete loop').props.onPress());
  expect(content()).toContain('Permanently removes batch ffffff (3 steps)');
  fixture.computers[0].connection = 'offline'; await render();
  expect(button('Confirm delete').props.disabled).toBe(true);
  expect(fixture.confirmLoopAction).not.toHaveBeenCalled();
});
it('shows a refused stale challenge and permits refresh without sending another effect', async () => {
  fixture.prepareLoopAction.mockRejectedValue(new Error('the loop changed since you read it'));
  await render();
  await act(async () => button('Approve brief').props.onPress());
  expect(content()).toContain('the loop changed');
  expect(fixture.confirmLoopAction).not.toHaveBeenCalled();
  await act(async () => button('Refresh').props.onPress());
  expect(fixture.readLoop).toHaveBeenCalledTimes(2);
});

it.each([
  'https://evil.example/org/repo/pull/12',
  'https://github.com@evil.example/org/repo/pull/12',
  'https://github.com.evil.example/org/repo/pull/12',
  'https://github.com/org/repo/issues/12',
  'https://github.com/org/repo/pull/12?redirect=elsewhere',
])('does not offer an external pull-request button for %s', async pr => {
  fixture.readLoop.mockResolvedValue({ ...detail, pr });
  await render();
  expect(button('Open pull request')).toBeUndefined();
});
it('offers canonical GitHub pull-request links', async () => {
  fixture.readLoop.mockResolvedValue({ ...detail, pr: 'https://github.com/partyline-sh/partyline/pull/12' });
  await render();
  expect(button('Open pull request')).toBeDefined();
});

it('reviews the whole batch and sends approval only after confirmation', async () => {
  const batch: LoopDetail = { ...detail, approvalScope: 'batch', brief: 'Step one', batchBriefs: ['Step one', 'Step two'] };
  fixture.readLoop.mockResolvedValue(batch);
  fixture.prepareLoopAction.mockResolvedValue({ token: 'batch-token', code: '4321', revision: 3, action: 'approve', detail: batch });
  await render();
  await act(async () => button('Approve batch').props.onPress());
  expect(content()).toContain('Step two');
  expect(button('Confirm approve batch').props.disabled).toBe(true);
  const input = rendered!.root.findByProps({ accessibilityLabel: 'Four digit confirmation code' });
  await act(async () => input.props.onChangeText('4321'));
  await act(async () => button('Confirm approve batch').props.onPress());
  expect(fixture.confirmLoopAction).toHaveBeenCalledWith('mac', 'abcdef', expect.objectContaining({ token: 'batch-token' }), '4321', '');
});
