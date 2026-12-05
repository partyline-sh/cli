import { env, runInDurableObject, runDurableObjectAlarm, fetchMock } from 'cloudflare:test';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import worker from './index';
import { clientAddress } from '../../relay/src/client-address';
import { PushStore } from './store';
import { authorized, digest, random } from './security';
import type { Delivery } from './providers';
declare module 'cloudflare:test' { interface ProvidedEnv extends Env {} }
type Credentials = {handle: string; secret: string};
const conversation = 'a'.repeat(64);
const call = (path: string, body: unknown, ip = '192.0.2.1') => worker.fetch(new Request('https://push.test' + path, {
  method: 'POST', headers: {'Content-Type': 'application/json', 'CF-Connecting-IP': ip}, body: JSON.stringify(body),
}), env);
const storeFor = (c: Credentials) => env.PUSH.get(env.PUSH.idFromName('tokens:' + c.handle.slice(0, 2)));
let nextAddress = 10;
async function register(): Promise<Credentials> {
  const response = await call('/register', {provider: 'apns', token: random()}, `192.0.2.${nextAddress++}`);
  expect(response.status).toBe(201);
  return response.json();
}
async function fake(c: Credentials, result: Delivery = 'sent') {
  const send = vi.fn(async () => result);
  await runInDurableObject(storeFor(c), instance => { instance.provider = {send}; });
  return send;
}
beforeEach(() => { fetchMock.activate(); fetchMock.disableNetConnect(); });
afterEach(() => { vi.restoreAllMocks(); fetchMock.deactivate(); });

it('registers random credentials, stores only token/handle/hash and rejects token takeover across addresses', async () => {
  const token = random();
  const a = await call('/register', {provider: 'apns', token}, '198.51.100.1');
  const credentials = await a.json<Credentials>();
  expect(credentials.handle).toMatch(/^[a-f0-9]{66}$/);
  expect(credentials.secret).toMatch(/^[a-f0-9]{64}$/);
  expect((await call('/register', {provider: 'apns', token: token.toUpperCase()}, '198.51.100.2')).status).toBe(409);
  await runInDurableObject(storeFor(credentials), async (_, state) => {
    const rows = state.storage.sql.exec('SELECT * FROM registrations WHERE handle=?', credentials.handle).toArray();
    expect(rows).toEqual([{handle: credentials.handle, provider: 'apns', token, secret: await digest(credentials.secret)}]);
    expect(JSON.stringify(rows)).not.toContain(credentials.secret);
  });
});
it('checks send/delete secrets using the native fixed-size comparison, including missing handles', async () => {
  const compare = vi.spyOn(crypto.subtle, 'timingSafeEqual');
  expect(await authorized('a'.repeat(64), await digest('a'.repeat(64)))).toBe(true);
  expect(await authorized('b'.repeat(64), await digest('a'.repeat(64)))).toBe(false);
  expect(compare.mock.calls.every(([a, b]) => a.byteLength === 64 && b.byteLength === 64)).toBe(true);
  const c = await register(), send = await fake(c);
  for (const path of ['/send', '/delete']) expect((await call(path,
    {...c, secret: '0'.repeat(64), ...(path === '/send' ? {conversation} : {})})).status).toBe(401);
  expect((await call('/send', {handle: '0'.repeat(66), secret: '0'.repeat(64), conversation})).status).toBe(401);
  expect(send).not.toHaveBeenCalled();
});
it('serializes concurrent conversation sends, survives reconstruction and allows the exact 60-second boundary', async () => {
  const c = await register(), send = await fake(c);
  const results = await Promise.all(Array.from({length: 8}, () => call('/send', {...c, conversation})));
  expect(results.map(r => r.status).sort()).toEqual([200, 429, 429, 429, 429, 429, 429, 429]);
  expect(send).toHaveBeenCalledTimes(1);
  await runInDurableObject(storeFor(c), async (_, state) => {
    const row = state.storage.sql.exec<{provider: string; token: string}>('SELECT provider,token FROM registrations WHERE handle=?', c.handle).one();
    const phone = await digest(row.provider + ':' + row.token);
    const reconstructed = new PushStore(state, env);
    reconstructed.provider = {send: async () => 'sent'};
    expect((await reconstructed.send(c.handle, c.secret, conversation)).status).toBe(429);
    const at = state.storage.sql.exec<{at: number}>('SELECT at FROM alerts WHERE phone=?', phone).one().at;
    vi.spyOn(Date, 'now').mockReturnValue(at + 60_000);
    expect((await reconstructed.send(c.handle, c.secret, conversation)).status).toBe(200);
  });
});
it('enforces a rolling 60/hour per phone across conversations and preserves other phones', async () => {
  const c = await register(); await fake(c);
  const first = Date.now();
  for (let i = 0; i < 60; i++) expect((await call('/send', {...c, conversation: i.toString(16).padStart(64, '0')})).status).toBe(200);
  expect((await call('/send', {...c, conversation})).status).toBe(429);
  const other = await register(); await fake(other);
  expect((await call('/send', {...other, conversation})).status).toBe(200);
  vi.spyOn(Date, 'now').mockReturnValue(first + 3_600_000 + 1000);
  expect((await call('/send', {...c, conversation})).status).toBe(200);
});
it('limits registration attempts per address, groups IPv6 /64s and expires address state', async () => {
  const now = Date.now();
  vi.spyOn(Date, 'now').mockReturnValue(now);
  const prefix = '2001:db8:' + random().slice(0, 4) + ':1';
  const ip = prefix + '::1';
  for (let i = 0; i < 10; i++) expect((await call('/register', {provider: 'fcm', token: random()}, ip)).status).toBe(201);
  expect((await call('/register', {provider: 'fcm', token: random()}, prefix + '::2')).status).toBe(429);
  vi.spyOn(Date, 'now').mockReturnValue(now + 3_600_000);
  expect((await call('/register', {provider: 'fcm', token: random()}, ip)).status).toBe(201);
  const address = await digest(clientAddress(ip));
  const limiter = env.PUSH.get(env.PUSH.idFromName('address:' + address));
  await runInDurableObject(limiter, (_, state) => {
    expect(state.storage.sql.exec('SELECT * FROM attempts').toArray()).toEqual([{at: now + 3_600_000}]);
  });
  vi.spyOn(Date, 'now').mockReturnValue(now + 7_200_000);
  await runDurableObjectAlarm(limiter);
  await runInDurableObject(limiter, (_, state) => {
    expect(state.storage.sql.exec('SELECT * FROM attempts').toArray()).toEqual([]);
  });
});
it('deletes dead registrations; hashed quotas survive cleanup and retries consume quota', async () => {
  const c = await register(); await fake(c, 'retry');
  expect((await call('/send', {...c, conversation})).status).toBe(503);
  expect((await call('/send', {...c, conversation})).status).toBe(429);
  await fake(c, 'dead');
  expect((await call('/send', {...c, conversation: 'b'.repeat(64)})).status).toBe(410);
  expect((await call('/delete', c)).status).toBe(401);
  await runInDurableObject(storeFor(c), (_, state) => {
    expect(JSON.stringify(state.storage.sql.exec('SELECT * FROM alerts').toArray())).not.toContain(c.handle);
    expect(state.storage.sql.exec('SELECT * FROM registrations WHERE handle=?', c.handle).toArray()).toEqual([]);
  });
});
it('authenticated deletion revokes sends and permits a fresh registration', async () => {
  const token = random(), response = await call('/register', {provider: 'fcm', token}, '203.0.113.42');
  const c = await response.json<Credentials>(); await fake(c);
  expect((await call('/delete', c)).status).toBe(200);
  expect((await call('/send', {...c, conversation})).status).toBe(401);
  const next = await call('/register', {provider: 'fcm', token}, '203.0.113.43');
  expect(next.status).toBe(201);
  expect(await next.json()).not.toEqual(c);
});
it('alarms discard old conversation digests without discarding live registrations', async () => {
  const c = await register(); await fake(c);
  await call('/send', {...c, conversation});
  vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 3_600_001);
  await runDurableObjectAlarm(storeFor(c));
  await runInDurableObject(storeFor(c), async (_, state) => {
    const row = state.storage.sql.exec<{provider: string; token: string}>('SELECT provider,token FROM registrations WHERE handle=?', c.handle).one();
    const phone = await digest(row.provider + ':' + row.token);
    expect(state.storage.sql.exec('SELECT * FROM alerts WHERE phone=?', phone).toArray()).toEqual([]);
    expect(state.storage.sql.exec('SELECT * FROM registrations WHERE handle=?', c.handle).toArray()).toHaveLength(1);
  });
});

it('preserves phone quotas across deletion and re-registration from another address', async () => {
  const token = random();
  const first = await call('/register', {provider: 'fcm', token}, '203.0.113.81');
  const a = await first.json<Credentials>(); await fake(a);
  for (let i = 0; i < 60; i++) expect((await call('/send', {...a, conversation: i.toString(16).padStart(64, '0')})).status).toBe(200);
  expect((await call('/delete', a)).status).toBe(200);
  const next = await call('/register', {provider: 'fcm', token}, '203.0.113.82');
  const b = await next.json<Credentials>(); const send = await fake(b);
  expect((await call('/send', {...b, conversation})).status).toBe(429);
  expect(send).not.toHaveBeenCalled();
});
it('schedules the earliest expiry and re-arms cleanup for newer records', async () => {
  const limiter = env.PUSH.get(env.PUSH.newUniqueId());
  const start = Date.now();
  vi.spyOn(Date, 'now').mockReturnValue(start);
  expect(await limiter.allowRegistration()).toBe(true);
  vi.spyOn(Date, 'now').mockReturnValue(start + 60_000);
  expect(await limiter.allowRegistration()).toBe(true);
  await runInDurableObject(limiter, async (_, state) => {
    expect(await state.storage.getAlarm()).toBe(start + 3_600_000);
  });
  vi.spyOn(Date, 'now').mockReturnValue(start + 3_600_000);
  await runDurableObjectAlarm(limiter);
  await runInDurableObject(limiter, async (_, state) => {
    expect(state.storage.sql.exec('SELECT * FROM attempts').toArray()).toEqual([{at: start + 60_000}]);
    expect(await state.storage.getAlarm()).toBe(start + 3_660_000);
  });
});

it('never logs a failed provider send or exposes its details in the response', async () => {
  const spies = ['log', 'warn', 'error', 'info', 'debug'].map(method =>
    vi.spyOn(console, method as 'log').mockImplementation(() => {}));
  const c = await register(), send = await fake(c, 'retry');
  const response = await call('/send', {...c, conversation});
  expect(send).toHaveBeenCalledTimes(1);
  expect(response.status).toBe(503);
  expect(response.headers.get('Cache-Control')).toBe('no-store');
  expect(await response.text()).toBe('{}');
  for (const spy of spies) expect(spy).not.toHaveBeenCalled();
});
