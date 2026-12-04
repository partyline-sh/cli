import { beforeEach, expect, it, vi } from 'vitest';
import { pushDevice } from '../src/runtime/mailbox/push-device';
const mocks = vi.hoisted(() => ({ permissions: vi.fn(), ask: vi.fn(), token: vi.fn(), listen: vi.fn(), get: vi.fn(), set: vi.fn(), channel: vi.fn(), register: vi.fn(), os: 'ios' }));
vi.mock('../src/runtime/mailbox/background', () => ({ registerBackgroundDelivery: mocks.register }));
vi.mock('react-native', () => ({ Platform: { get OS() { return mocks.os; } } }));
vi.mock('expo-notifications', () => ({ setNotificationChannelAsync: mocks.channel, AndroidImportance: { HIGH: 4 }, getPermissionsAsync: mocks.permissions, requestPermissionsAsync: mocks.ask,
  getDevicePushTokenAsync: mocks.token, addPushTokenListener: mocks.listen }));
vi.mock('expo-secure-store', () => ({ WHEN_UNLOCKED_THIS_DEVICE_ONLY: 'unlocked', getItemAsync: mocks.get, setItemAsync: mocks.set }));
beforeEach(() => {
  vi.clearAllMocks(); vi.unstubAllGlobals(); mocks.os = 'ios'; mocks.permissions.mockResolvedValue({ granted: false });
  mocks.ask.mockResolvedValue({ granted: false }); mocks.token.mockResolvedValue({ type: 'ios', data: 'A'.repeat(64) });
});
it('asks permission only when requested and obtains the APNs device token after approval', async () => {
  expect(await pushDevice.token(false)).toBeUndefined(); expect(mocks.ask).not.toHaveBeenCalled();
  expect(await pushDevice.token(true)).toBeUndefined(); expect(mocks.token).not.toHaveBeenCalled();
  mocks.ask.mockResolvedValue({ granted: true }); expect(await pushDevice.token(true)).toBe('a'.repeat(64));
  mocks.os = 'web'; vi.clearAllMocks(); expect(await pushDevice.token(true)).toBeUndefined(); expect(mocks.permissions).not.toHaveBeenCalled();
});
it('uses event tokens without querying again, ignores duplicate tokens and keeps push secrets in the private unlocked keychain', async () => {
  let listener!: (token: object) => void;
  mocks.listen.mockImplementation(callback => { listener = callback; return { remove: vi.fn() }; });
  const change = vi.fn(); pushDevice.listen(change);
  listener({ type: 'ios', data: 'b'.repeat(64) }); listener({ type: 'ios', data: 'b'.repeat(64) });
  expect(change).toHaveBeenCalledExactlyOnceWith('b'.repeat(64)); expect(mocks.token).not.toHaveBeenCalled();
  await pushDevice.save([]);
  expect(mocks.set).toHaveBeenCalledWith('partyline.push.registrations.v1', '[]', { keychainAccessible: 'unlocked', requireAuthentication: false });
});
it('uses HTTPS JSON without redirects, treats deleted handles as gone and rejects invalid service addresses', async () => {
  const fetch = vi.fn(async () => new Response('{"handle":"opaque"}')); vi.stubGlobal('fetch', fetch);
  await pushDevice.post('https://push.test', 'register', { provider: 'apns', token: 'a'.repeat(64) });
  expect(fetch).toHaveBeenCalledWith('https://push.test/register', expect.objectContaining({ method: 'POST', redirect: 'error' }));
  await expect(pushDevice.post('http://push.test', 'register', {})).rejects.toThrow();
  await expect(pushDevice.post('https://user@push.test', 'register', {})).rejects.toThrow();
  fetch.mockResolvedValue(new Response('', { status: 401 })); expect(await pushDevice.post('https://push.test', 'delete', {})).toEqual({});
});

it('creates the Android channel before permission and uses case-sensitive native FCM tokens', async () => {
  mocks.os = 'android'; mocks.ask.mockResolvedValue({ granted: true });
  mocks.token.mockResolvedValue({ type: 'android', data: 'FCM:Abc_123-xyz' });
  expect(pushDevice.provider()).toBe('fcm');
  expect(await pushDevice.token(true)).toBe('FCM:Abc_123-xyz');
  expect(mocks.channel).toHaveBeenCalledWith('partyline-activity', { name: 'Message activity', importance: 4 });
  expect(mocks.channel.mock.invocationCallOrder[0]).toBeLessThan(mocks.ask.mock.invocationCallOrder[0]);
  expect(mocks.register).toHaveBeenCalledOnce();
  let listener!: (token: object) => void;
  mocks.listen.mockImplementation(callback => { listener = callback; return { remove: vi.fn() }; });
  const change = vi.fn(); pushDevice.listen(change);
  listener({ type: 'android', data: 'FCM:Abc_123-xyz' });
  listener({ type: 'android', data: 'FCM:Changed' });
  listener({ type: 'android', data: 'FCM:Changed' });
  listener({ type: 'ios', data: 'c'.repeat(64) });
  listener({ type: 'android', data: 'bad token' });
  expect(change).toHaveBeenCalledExactlyOnceWith('FCM:Changed');
});
it('keeps denied permission and missing Firebase from registering alerts', async () => {
  mocks.os = 'android'; expect(await pushDevice.token(true)).toBeUndefined();
  expect(mocks.token).not.toHaveBeenCalled(); expect(mocks.register).not.toHaveBeenCalled();
  mocks.permissions.mockResolvedValue({ granted: true }); mocks.token.mockRejectedValue(Error('Firebase unavailable'));
  await expect(pushDevice.token(false)).rejects.toThrow(); expect(mocks.register).not.toHaveBeenCalled();
});
