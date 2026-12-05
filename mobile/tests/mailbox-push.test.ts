import { beforeEach, expect, it, vi } from 'vitest';
import { PushDelivery } from '../src/runtime/mailbox/push';
import type { PushRegistration } from '../src/runtime/mailbox/push-device';
const mocks = vi.hoisted(() => ({ token: vi.fn(), listen: vi.fn(), load: vi.fn(), save: vi.fn(), post: vi.fn(), provider: vi.fn(() => 'apns') }));
vi.mock('../src/runtime/mailbox/push-device', () => ({ pushDevice: mocks }));
const send = vi.fn(), error = vi.fn(), address = 'https://push.test';
let delivery: PushDelivery, saved: PushRegistration[], change: (token: string) => void;
const credentials = { handle: 'a'.repeat(66), secret: 'b'.repeat(64) };
async function info(machine: string, value = address) {
  await delivery.on(machine);
  const request = send.mock.calls.at(-1)![1];
  expect(request.type).toBe('push_info');
  delivery.result(machine, { type: 'push_result', id: request.id, status: 'ok', data: { address: value } });
  await delivery.idle();
}
beforeEach(() => {
  vi.clearAllMocks(); saved = [];
  mocks.token.mockResolvedValue('c'.repeat(64));
  mocks.load.mockImplementation(async () => structuredClone(saved));
  mocks.save.mockImplementation(async value => { saved = structuredClone(value); });
  mocks.post.mockResolvedValue(credentials);
  mocks.listen.mockImplementation(callback => { change = callback; return { remove: vi.fn() }; });
  delivery = new PushDelivery(send, error);
});
it('asks permission only on explicit opt-in, obtains the Mac address and sends the registered handle and secret', async () => {
  await delivery.on('one', true); expect(mocks.token).toHaveBeenCalledWith(true);
  const request = send.mock.calls.at(-1)![1];
  expect(delivery.result('other', { type: 'push_result', id: request.id, status: 'ok' })).toBe(false);
  expect(delivery.result('one', { type: 'push_result', id: request.id, status: 'ok', data: { address } })).toBe(true);
  await delivery.idle();
  expect(mocks.post).toHaveBeenCalledWith(address, 'register', { provider: 'apns', token: 'c'.repeat(64) });
  expect(send).toHaveBeenLastCalledWith('one', expect.objectContaining({ type: 'push_set', data: credentials }));
  expect(saved[0].machines).toEqual(['one']);
});
it('shares one registration between Macs and deletes only after the last delivery is off or unpaired', async () => {
  await info('one'); await info('two');
  expect(mocks.post.mock.calls.filter(([, path]) => path === 'register')).toHaveLength(1);
  await delivery.off('one'); expect(saved[0].machines).toEqual(['two']);
  expect(mocks.post.mock.calls.filter(([, path]) => path === 'delete')).toHaveLength(0);
  await delivery.off('two'); expect(saved).toEqual([]);
  expect(mocks.post).toHaveBeenLastCalledWith(address, 'delete', credentials);
  expect(send).toHaveBeenLastCalledWith('two', expect.objectContaining({ type: 'push_set', data: { handle: '', secret: '' } }));
});
it('refreshes the token and both Mac credentials through the token listener', async () => {
  await info('one'); await info('two'); mocks.token.mockResolvedValue('d'.repeat(64));
  const tokenCalls = mocks.token.mock.calls.length;
  change('d'.repeat(64)); await delivery.idle();
  expect(mocks.token).toHaveBeenCalledTimes(tokenCalls);
  for (const machine of ['one', 'two']) {
    const request = send.mock.calls.filter(([id, m]) => id === machine && m.type === 'push_info').at(-1)![1];
    delivery.result(machine, { type: 'push_result', id: request.id, status: 'ok', data: { address } });
  }
  await delivery.idle();
  expect(mocks.post).toHaveBeenCalledWith(address, 'delete', credentials);
  expect(mocks.post).toHaveBeenLastCalledWith(address, 'register', { provider: 'apns', token: 'd'.repeat(64) });
  expect(saved[0].machines.sort()).toEqual(['one', 'two']); expect(saved[0].token).toBe('d'.repeat(64));
});
it('keeps late replies and denied permission from registering after off, and retries pending paired commands', async () => {
  await delivery.on('one'); const request = send.mock.calls.at(-1)![1];
  delivery.retry(); expect(send.mock.calls.filter(([, m]) => m.id === request.id)).toHaveLength(2);
  await delivery.off('one');
  expect(delivery.result('one', { type: 'push_result', id: request.id, status: 'ok', data: { address } })).toBe(false);
  expect(mocks.post).not.toHaveBeenCalled();
  mocks.token.mockResolvedValue(undefined); await delivery.on('two', true);
  expect(send.mock.calls.filter(([machine]) => machine === 'two')).toHaveLength(0);
});
it('retains cleanup credentials after HTTP failures, rejects invalid addresses, and never publishes raw errors', async () => {
  await info('one'); mocks.post.mockRejectedValueOnce(Error('secret canary'));
  await delivery.off('one'); expect(saved).toHaveLength(1); expect(error).toHaveBeenLastCalledWith('one');
  await delivery.off('one'); expect(saved).toHaveLength(0);
  await info('two', 'http://push.test'); expect(error).toHaveBeenLastCalledWith('two');
  expect(JSON.stringify(error.mock.calls)).not.toContain('canary');
});
it('cleans up registration when off races an in-flight register', async () => {
  let respond!: (value: unknown) => void;
  mocks.post.mockImplementationOnce(() => new Promise(resolve => { respond = resolve; }));
  await delivery.on('one'); const request = send.mock.calls.at(-1)![1];
  delivery.result('one', { type: 'push_result', id: request.id, status: 'ok', data: { address } });
  await vi.waitFor(() => expect(mocks.post).toHaveBeenCalled());
  const off = delivery.off('one'); respond(credentials); await off;
  expect(saved).toEqual([]);
  expect(send.mock.calls.filter(([, m]) => m.type === 'push_set' && m.data.handle)).toHaveLength(0);
});

it('retries orphan cleanup after unpair across an app restart and does no network work for old installations', async () => {
  await delivery.prune(['one']); expect(mocks.post).not.toHaveBeenCalled();
  await info('one'); mocks.post.mockRejectedValueOnce(Error('offline'));
  await delivery.off('one'); expect(saved).toHaveLength(1);
  delivery.dispose(); delivery = new PushDelivery(send, error);
  await delivery.prune([]); expect(saved).toEqual([]);
});

it('registers FCM through the shared registration and token rotation lifecycle', async () => {
  mocks.provider.mockReturnValue('fcm'); mocks.token.mockResolvedValue('FCM:Original_Token-1');
  await info('one');
  expect(mocks.post).toHaveBeenLastCalledWith(address, 'register', { provider: 'fcm', token: 'FCM:Original_Token-1' });
  change('FCM:Rotated_Token-2'); await delivery.idle();
  const request = send.mock.calls.at(-1)![1];
  delivery.result('one', { type: 'push_result', id: request.id, status: 'ok', data: { address } });
  await delivery.idle();
  expect(mocks.post).toHaveBeenCalledWith(address, 'delete', credentials);
  expect(mocks.post).toHaveBeenLastCalledWith(address, 'register', { provider: 'fcm', token: 'FCM:Rotated_Token-2' });
});

it('contains Firebase failures so delivery on open can continue without alert registration', async () => {
  mocks.token.mockRejectedValue(Error('Firebase configuration missing'));
  await expect(delivery.on('one', true)).resolves.toBeUndefined();
  expect(error).toHaveBeenCalledWith('one'); expect(send).not.toHaveBeenCalled(); expect(mocks.post).not.toHaveBeenCalled();
});
