import { env, runInDurableObject, runDurableObjectAlarm } from 'cloudflare:test';
import { beforeEach, expect, it } from 'vitest';
import { hash, type Env } from './index';
import { CAPACITY, RETENTION } from './mailbox-store';
declare module 'cloudflare:test' { interface ProvidedEnv extends Env {} }
const id = '11'.repeat(16), phone = '33'.repeat(16), token = '22'.repeat(32);
const device = '44'.repeat(32), locked = '55'.repeat(32), other = '66'.repeat(16);
let relay: DurableObjectStub;
beforeEach(async () => {
  relay = env.RELAY.get(env.RELAY.newUniqueId());
  const machineHash = await hash(token), deviceHash = await hash(device);
  await runInDurableObject(relay, (_, state) => {
    state.storage.sql.exec('INSERT INTO machines VALUES(?,?)', id, machineHash);
    state.storage.sql.exec('INSERT INTO devices VALUES(?,?,?),(?,?,?),(?,?,?)', id, phone, deviceHash, id, other, machineHash, other, phone, machineHash);
  });
});
const post = (path: string, extra = {}, auth = token) => relay.fetch('https://relay.test' + path, {
  method: 'POST', body: JSON.stringify({ id, phone, token: auth, ...extra }),
});
const put = (seq = 1, data = btoa('opaque ciphertext')) => post('/mailbox/put', { envelopes: [{ seq, data }] });
type Listing = { envelopes: { seq: number; data: string }[]; ack: number; high: number; tombstones: { from: number; to: number }[] };
const read = async (response: Response) => response.json() as Promise<Listing>;
const list = (extra = {}, auth = device) => post('/mailbox/list', extra, auth);
it('batches opaque ciphertext, lists in order, retries without writes and rejects conflicts atomically', async () => {
  expect((await post('/mailbox/put', { envelopes: [1, 2, 3].map(seq => ({ seq, data: btoa('cipher' + seq) })) })).status).toBe(200);
  const changes = () => runInDurableObject(relay, (_, state) => state.storage.sql.exec<{ n: number }>('SELECT total_changes() AS n').one().n);
  const before = await changes();
  expect((await put(2, btoa('cipher2'))).status).toBe(200);
  expect(await changes()).toBe(before);
  expect((await put(2, btoa('different'))).status).toBe(409);
  expect((await put(5)).status).toBe(409);
  expect((await read(await list())).envelopes.map((r: { seq: number }) => r.seq)).toEqual([1, 2, 3]);
  expect((await post('/mailbox/put', { envelopes: [{ seq: 4, data: btoa('four') }, { seq: 6, data: btoa('six') }] })).status).toBe(409);
  expect((await post('/mailbox/put', { envelopes: [{ seq: 4, data: btoa('four') }, { seq: 2, data: btoa('changed') }] })).status).toBe(409);
  expect((await read(await list())).high).toBe(3);
});
it('deduplicates equal positions inside a batch and refuses different bytes before writing', async () => {
  expect((await post('/mailbox/put', { envelopes: [{ seq: 1, data: 'YQ==' }, { seq: 1, data: 'Yg==' }] })).status).toBe(409);
  expect((await read(await list())).high).toBe(0);
  expect(await (await post('/mailbox/put', { envelopes: [{ seq: 1, data: 'YQ==' }, { seq: 1, data: 'YQ==' }] })).json()).toEqual({ high: 1 });
  expect((await read(await list())).envelopes).toEqual([{ seq: 1, data: 'YQ==' }]);
});
it('acks monotonically only within accepted positions and never resurrects deleted rows', async () => {
  await put();
  expect((await post('/mailbox/ack', { seq: 2 }, device)).status).toBe(403);
  expect(await (await post('/mailbox/ack', { seq: 1 }, device)).json()).toEqual({ ack: 1 });
  expect(await (await post('/mailbox/ack', { seq: 0 }, device)).json()).toEqual({ ack: 1 });
  expect((await read(await list())).envelopes).toEqual([]);
  expect(await (await post('/mailbox/put', { envelopes: [1, 2].map(seq => ({ seq, data: btoa('opaque ciphertext') })) })).json()).toEqual({ high: 2 });
  expect((await read(await list())).envelopes.map(row => row.seq)).toEqual([2]);
});
it('scopes device and mailbox digests to a machine and phone and restricts mailbox tokens to list/ack', async () => {
  await put();
  expect((await post('/mailbox/token', { digest: await hash(locked) })).status).toBe(200);
  expect((await list({}, locked)).status).toBe(200);
  expect((await list({ phone: other }, locked)).status).toBe(403);
  expect((await list({ id: other }, locked)).status).toBe(403);
  expect((await list({ phone: other })).status).toBe(403);
  expect((await list({ id: other })).status).toBe(403);
  expect((await post('/mailbox/put', { envelopes: [{ seq: 2, data: btoa('two') }] }, locked)).status).toBe(403);
  expect((await post('/mailbox/token', { digest: '' }, locked)).status).toBe(403);
  expect((await post('/mailbox/token', { digest: await hash(device) })).status).toBe(200);
  expect((await list({}, locked)).status).toBe(403);
  await post('/mailbox/token', { digest: '' });
  await runInDurableObject(relay, (_, state) => {
    const row = state.storage.sql.exec<{ digest: string | null }>('SELECT digest FROM mailbox').one();
    expect(row.digest).toBeNull();
  });
});
it('revokes ciphertext, positions and mailbox digest together with the device', async () => {
  await put(); await post('/mailbox/token', { digest: await hash(locked) });
  expect((await post('/device-revoke')).status).toBe(200);
  expect((await list({}, locked)).status).toBe(403);
  expect((await list()).status).toBe(403);
  await runInDurableObject(relay, (_, state) => {
    for (const table of ['mailbox', 'mailbox_envelopes'])
      expect(state.storage.sql.exec(`SELECT * FROM ${table}`).toArray()).toEqual([]);
  });
});
it('uses the contract without a body capability and leaves legacy routes unchanged', async () => {
  expect((await post('/status', { capabilities: undefined })).status).toBe(200);
  for (const [seq, data] of [[0, 'YQ=='], [1.5, 'YQ=='], [1, '%%%'], [1, btoa('a'.repeat(32769))]])
    expect((await post('/mailbox/put', { envelopes: [{ seq, data }] })).status).toBe(403);
  expect((await read(await list())).high).toBe(0);
});
it('bounds streamed bodies and headers, including missing or dishonest content lengths', async () => {
  for (const headers of [{} as Record<string, string>, { 'Content-Length': '1' }]) {
    expect((await relay.fetch('https://relay.test/mailbox/put', { method: 'POST', headers, body: 'x'.repeat(524289) })).status).toBe(413);
  }
  expect((await relay.fetch('https://relay.test/mailbox/list', { method: 'POST', headers: { 'X-Large': 'x'.repeat(4096) }, body: '{}' })).status).toBe(431);
});
it('persists failed-token budget and expires it with the shared alarm', async () => {
  for (let i = 0; i < 32; i++) expect((await list({}, '99'.repeat(32))).status).toBe(403);
  expect((await list()).status).toBe(429);
  expect((await relay.fetch('https://relay.test/mailbox/list', {
    method: 'POST', headers: { 'CF-Connecting-IP': '198.51.100.2' },
    body: JSON.stringify({ id, phone, token: device, capabilities: ['mailbox'] }),
  })).status).toBe(200);
  await runInDurableObject(relay, (_, state) => {
    state.storage.sql.exec('UPDATE mailbox_failures SET until=0');
  });
  await runDurableObjectAlarm(relay);
  expect((await list()).status).toBe(200);
});
it('expires and caps from the shared alarm, retains tombstones and stops scheduling when empty', async () => {
  await post('/mailbox/put', { envelopes: [1, 2, 3].map(seq => ({ seq, data: btoa('cipher') })) });
  await runInDurableObject(relay, (_, state) => {
    state.storage.sql.exec('UPDATE mailbox_envelopes SET at=? WHERE seq=1', Date.now() - RETENTION);
    state.storage.sql.exec('UPDATE mailbox_envelopes SET size=? WHERE seq=2', CAPACITY);
    state.storage.sql.exec('UPDATE mailbox SET bytes=?', CAPACITY + 12);
  });
  await runDurableObjectAlarm(relay);
  const result = await read(await list());
  expect(result.tombstones).toEqual([{ from: 1, to: 2 }]);
  expect(result.envelopes.map((r: { seq: number }) => r.seq)).toEqual([3]);
  await runInDurableObject(relay, (_, state) => {
    state.storage.sql.exec('UPDATE mailbox_envelopes SET at=?', Date.now() - RETENTION);
  });
  await runDurableObjectAlarm(relay);
  expect((await read(await list())).tombstones).toEqual([{ from: 1, to: 3 }]);
  expect(await (await post('/mailbox/put', { envelopes: [2, 3, 4].map(seq => ({ seq, data: btoa('cipher') })) })).json()).toEqual({ high: 4 });
  expect((await read(await list())).envelopes.map(row => row.seq)).toEqual([4]);
  await post('/mailbox/ack', { seq: 4 }, device);
  await runDurableObjectAlarm(relay);
  await runInDurableObject(relay, async (_, state) => expect(await state.storage.getAlarm()).toBeNull());
});
it('handles multi-statement batches, pagination and schema reinitialization without storing raw secrets', async () => {
  const envelopes = Array.from({ length: 40 }, (_, i) => ({ seq: i + 1, data: btoa('opaque' + i) }));
  expect((await post('/mailbox/put', { envelopes })).status).toBe(200);
  await post('/mailbox/token', { digest: await hash(locked) });
  await runInDurableObject(relay, async (_, state) => {
    const { initMailbox } = await import('./mailbox-store');
    initMailbox(state.storage.sql);
    const stored = JSON.stringify(state.storage.sql.exec('SELECT * FROM mailbox').toArray());
    expect(stored).not.toContain(locked);
    expect(stored).not.toContain(token);
    expect(stored).not.toContain(device);
    expect(stored).toContain(await hash(locked));
  });
  const first = await read(await list());
  expect(first.envelopes).toEqual(envelopes.slice(0, 10));
  expect((await read(await list({ after: 10 }))).envelopes).toEqual(envelopes.slice(10, 20));
  expect((await read(await list())).high).toBe(40);
});
it('preserves earlier socket alarms and reschedules retention after its size sweep', async () => {
  // Far enough ahead that a slow machine cannot reach it before the put reads it back.
  const deadline = Date.now() + 60_000;
  await runInDurableObject(relay, async (_, state) => state.storage.setAlarm(deadline));
  await put();
  await runInDurableObject(relay, async (_, state) => expect(await state.storage.getAlarm()).toBe(deadline));
  await runDurableObjectAlarm(relay);
  await runInDurableObject(relay, async (_, state) => {
    const alarm = await state.storage.getAlarm();
    expect(alarm).toBeGreaterThan(Date.now() + RETENTION - 10000);
    expect(alarm).toBeLessThanOrEqual(Date.now() + RETENTION);
  });
});
it('refuses HTTP, non-POST methods and a foreign machine token', async () => {
  expect((await relay.fetch('http://relay.test/mailbox/list', { method: 'POST', body: '{}' })).status).toBe(403);
  expect((await relay.fetch('https://relay.test/mailbox/list')).status).toBe(404);
  expect((await post('/mailbox/put', { id: other, envelopes: [{ seq: 1, data: btoa('cipher') }] })).status).toBe(403);
});
