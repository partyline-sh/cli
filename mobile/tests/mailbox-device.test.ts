import { beforeEach, expect, it, vi } from 'vitest';
import { sha256 } from '@noble/hashes/sha256';
import { bytesToHex } from '@noble/hashes/utils';
import { deliverySettings, deviceMailbox, mailboxTransport, tokenDigest } from '../src/runtime/mailbox/device';
import type { PairedComputer } from '../src/runtime/storage';
vi.mock('react-native', () => ({ Platform: { OS: 'android' } }));
const mocks = vi.hoisted(() => ({ secure: new Map<string, string>(), prepare: vi.fn(), open: vi.fn(), exec: vi.fn() }));
vi.mock('expo', () => ({ requireNativeModule: (name: string) => {
  if (name !== 'MailboxFiles') throw Error('Wrong module'); return { prepare: mocks.prepare };
} }));
vi.mock('expo-sqlite', () => ({ defaultDatabaseDirectory: '/private/app/SQLite', openDatabaseAsync: mocks.open }));
vi.mock('expo-secure-store', () => ({ AFTER_FIRST_UNLOCK_THIS_DEVICE_ONLY: 'after-unlock', WHEN_UNLOCKED_THIS_DEVICE_ONLY: 'unlocked',
  getItemAsync: vi.fn(async (key: string) => mocks.secure.get(key) ?? null),
  setItemAsync: vi.fn(async (key: string, value: string) => { mocks.secure.set(key, value); }),
  deleteItemAsync: vi.fn(async (key: string) => { mocks.secure.delete(key); }) }));
const computer = { machine: 'a'.repeat(32), phone: 'b'.repeat(32), relay: 'https://relay.test' } as PairedComputer;
beforeEach(() => { mocks.secure.clear(); vi.clearAllMocks(); vi.unstubAllGlobals(); });
it('keeps a random mailbox-only token in device-only secure storage and sends SHA-256', async () => {
  const first = await deliverySettings.save(computer.machine, true);
  expect(first.token).toMatch(/^[a-f0-9]{64}$/);
  expect(tokenDigest(first.token)).toBe(bytesToHex(sha256(new TextEncoder().encode(first.token))));
  const second = await deliverySettings.save('c'.repeat(32), true); expect(second.token).not.toBe(first.token);
  await deliverySettings.save(computer.machine, false);
  expect(await deliverySettings.load(computer.machine)).toEqual({ token: first.token, on: false });
  const secure = await import('expo-secure-store');
  expect(secure.setItemAsync).toHaveBeenCalledWith(expect.any(String), expect.any(String), { keychainAccessible: 'after-unlock', requireAuthentication: false });
  await deliverySettings.forget(computer.machine); expect(await deliverySettings.load(computer.machine)).toBeUndefined();
});
it('fails closed before opening SQLite without private permissions, then retries', async () => {
  mocks.prepare.mockRejectedValueOnce(Error('old binary'));
  await expect(deviceMailbox()).rejects.toThrow('old binary'); expect(mocks.open).not.toHaveBeenCalled();
  mocks.prepare.mockResolvedValue(undefined); mocks.open.mockResolvedValue({ execAsync: mocks.exec });
  await deviceMailbox();
  expect(mocks.prepare).toHaveBeenCalledWith('/private/app/SQLite/partyline-mailbox-v1');
  expect(mocks.open).toHaveBeenCalledWith('messages.sqlite', {}, '/private/app/SQLite/partyline-mailbox-v1');
  expect(mocks.prepare.mock.invocationCallOrder.at(-1)).toBeLessThan(mocks.open.mock.invocationCallOrder[0]);
  expect(mocks.exec).toHaveBeenCalledWith(expect.stringContaining('PRAGMA synchronous = FULL'));
  expect(mocks.exec).toHaveBeenCalledWith(expect.stringContaining('PRAGMA temp_store = MEMORY'));
});
it('matches the relay API with mailbox-only authentication, HTTPS and no redirects', async () => {
  const fetch = vi.fn(async (_url: string, _request: RequestInit) => new Response(JSON.stringify({ envelopes: [], tombstones: [], ack: 0, high: 0 })));
  vi.stubGlobal('fetch', fetch);
  const transport = mailboxTransport(computer, 'c'.repeat(64));
  expect(await transport.list(0)).toEqual({ envelopes: [], tombstones: [], ack: 0, high: 0 });
  const [url, request] = fetch.mock.calls[0] as unknown as [string, RequestInit];
  expect(url).toBe('https://relay.test/mailbox/list'); expect(request.redirect).toBe('error');
  expect(JSON.parse(request.body as string)).toEqual({ id: computer.machine, phone: computer.phone, token: 'c'.repeat(64), after: 0 });
  fetch.mockImplementation(async () => new Response('{"ack":1}')); await transport.ack(1);
  expect(fetch.mock.calls.at(-1)?.[0]).toBe('https://relay.test/mailbox/ack');
  expect(() => mailboxTransport({ ...computer, relay: 'http://relay.test' }, 'token')).toThrow('Invalid mailbox relay');
});
it('never surfaces response bodies or raw transport errors containing credentials', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response('private token', { status: 403 })));
  await expect(mailboxTransport(computer, 'private token').list(0)).rejects.toThrow('Mailbox could not be reached. Saved messages are kept.');
  vi.stubGlobal('fetch', vi.fn(async () => { throw Error('private token'); }));
  await expect(mailboxTransport(computer, 'private token').list(0)).rejects.toThrow('Mailbox could not be reached. Saved messages are kept.');
});
it('requires fresh opt-in and a fresh token for a replacement phone route', async () => {
  const first = await deliverySettings.save(computer.machine, true, computer.phone);
  expect(await deliverySettings.load(computer.machine, 'd'.repeat(32))).toBeUndefined();
  const second = await deliverySettings.save(computer.machine, true, 'd'.repeat(32));
  expect(second.token).not.toBe(first.token); expect(second.phone).toBe('d'.repeat(32));
});
