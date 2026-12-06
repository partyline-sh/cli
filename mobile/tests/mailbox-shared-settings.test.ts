import { beforeEach, expect, it, vi } from 'vitest';
import { deliverySettings } from '../src/runtime/mailbox/device';
const mocks = vi.hoisted(() => ({ legacy: new Map<string, string>(), shared: new Map<string, string>(), set: vi.fn(), remove: vi.fn() }));
vi.mock('react-native', () => ({ Platform: { OS: 'ios' } }));
vi.mock('expo', () => ({ requireNativeModule: () => ({
  deliveryGet: async (machine: string) => mocks.shared.get(machine) ?? null,
  deliverySet: mocks.set, deliveryForget: async (machine: string) => { mocks.shared.delete(machine); },
}) }));
vi.mock('expo-sqlite', () => ({ defaultDatabaseDirectory: '/unused', openDatabaseAsync: vi.fn() }));
vi.mock('expo-secure-store', () => ({ AFTER_FIRST_UNLOCK_THIS_DEVICE_ONLY: 'after', WHEN_UNLOCKED_THIS_DEVICE_ONLY: 'unlocked',
  getItemAsync: async (key: string) => mocks.legacy.get(key) ?? null, deleteItemAsync: mocks.remove }));
const machine = 'a'.repeat(32), phone = 'b'.repeat(32), token = 'c'.repeat(64), key = `partyline.mailbox.token.v1.${machine}`;
beforeEach(() => {
  vi.clearAllMocks(); mocks.legacy.clear(); mocks.shared.clear();
  mocks.set.mockImplementation(async (id, raw) => { mocks.shared.set(id, raw); });
  mocks.remove.mockImplementation(async key => { mocks.legacy.delete(key); });
});
it('migrates only the mailbox token and routing metadata, copying before deleting legacy secure storage', async () => {
  mocks.legacy.set(key, JSON.stringify({ token, on: true, phone, private: 'must not migrate' }));
  mocks.legacy.set('pairing-private', 'pairing secret');
  expect(await deliverySettings.load(machine, phone)).toEqual({ token, on: true, phone });
  expect(JSON.parse(mocks.shared.get(machine)!)).toEqual({ token, on: true, phone });
  expect(mocks.set.mock.invocationCallOrder[0]).toBeLessThan(mocks.remove.mock.invocationCallOrder[0]);
  expect(mocks.legacy.get('pairing-private')).toBe('pairing secret'); expect(mocks.legacy.has(key)).toBe(false);
  await deliverySettings.save(machine, true, phone, 'https://relay.test');
  expect(JSON.parse(mocks.shared.get(machine)!)).toEqual({ token, on: true, phone, relay: 'https://relay.test' });
});
it('keeps the original token when migration fails or the process dies between copying and deleting', async () => {
  mocks.legacy.set(key, JSON.stringify({ token, on: true, phone }));
  mocks.set.mockRejectedValueOnce(Error('locked keychain'));
  await expect(deliverySettings.load(machine)).rejects.toThrow(); expect(mocks.legacy.has(key)).toBe(true);
  mocks.remove.mockRejectedValueOnce(Error('interrupted'));
  await expect(deliverySettings.load(machine)).rejects.toThrow(); expect(mocks.shared.has(machine)).toBe(true);
  expect((await deliverySettings.load(machine))?.token).toBe(token); expect(mocks.legacy.has(key)).toBe(false);
});
it('does not migrate damaged settings and forgets both stores without touching pairing keys', async () => {
  mocks.legacy.set(key, JSON.stringify({ token: 'bad', on: true }));
  await expect(deliverySettings.load(machine)).rejects.toThrow('damaged'); expect(mocks.set).not.toHaveBeenCalled();
  mocks.legacy.set(key, JSON.stringify({ token, on: true, phone })); await deliverySettings.load(machine);
  await deliverySettings.forget(machine); expect(mocks.shared.has(machine)).toBe(false); expect(mocks.legacy.has(key)).toBe(false);
});
