import { env, runInDurableObject, runDurableObjectAlarm } from 'cloudflare:test';
import { beforeEach, expect, it } from 'vitest';
import { hash, type Env } from './index';
import { MailboxFailures } from './mailbox-limit';
import { CAPACITY, RETENTION, mailboxHeads, sweepMailbox } from './mailbox-store';
declare module 'cloudflare:test' { interface ProvidedEnv extends Env {} }
const id = '11'.repeat(16), phone = '33'.repeat(16), token = '22'.repeat(32);
let relay: DurableObjectStub;
beforeEach(async () => {
  relay = env.RELAY.get(env.RELAY.newUniqueId());
  const digest = await hash(token);
  await runInDurableObject(relay, (_, state) => {
    state.storage.sql.exec('INSERT INTO machines VALUES(?,?)', id, digest);
    state.storage.sql.exec('INSERT INTO devices VALUES(?,?,?)', id, phone, digest);
  });
});
const post = (path: string, extra = {}) => relay.fetch('https://relay.test/mailbox/' + path, {
  method: 'POST', body: JSON.stringify({ id, phone, token, ...extra }),
});
it('does not charge missing or revoked phones against a valid machine token', async () => {
  await relay.fetch('https://relay.test/device-revoke', { method: 'POST', body: JSON.stringify({ id, phone, token }) });
  for (let i = 0; i < 40; i++) {
    expect((await post('put', { envelopes: [{ seq: 1, data: 'YQ==' }] })).status).toBe(403);
    expect((await post('token', { phone: '77'.repeat(16), digest: '' })).status).toBe(403);
  }
  const other = '88'.repeat(16);
  await runInDurableObject(relay, async (_, state) => {
    state.storage.sql.exec('INSERT INTO devices VALUES(?,?,?)', id, other, await hash(token));
    expect(state.storage.sql.exec('SELECT * FROM mailbox_failures').toArray()).toEqual([]);
  });
  expect((await post('put', { phone: other, envelopes: [{ seq: 1, data: 'YQ==' }] })).status).toBe(200);
});
it('writes failed-token budgets once at the limit, preserves the block after reconstruction and bounds memory', async () => {
  await runInDurableObject(relay, (_, state) => {
    const sql = state.storage.sql, failures = new MailboxFailures();
    const changes = () => sql.exec<{ n: number }>('SELECT total_changes() AS n').one().n;
    const before = changes(), now = Date.now();
    for (let i = 0; i < 31; i++) expect(failures.record(sql, 'address-digest', now)).toBe(true);
    expect(changes()).toBe(before);
    expect(failures.record(sql, 'address-digest', now)).toBe(true);
    expect(changes()).toBe(before + 1);
    expect(new MailboxFailures().limited(sql, 'address-digest', now)).toBe(true);
    expect(failures.limited(sql, 'address-digest', now + 60000)).toBe(false);
    for (let i = 1; i < 256; i++) expect(failures.record(sql, 'address-' + i, now)).toBe(true);
    expect(failures.record(sql, 'overflow', now)).toBe(false);
    expect(failures.record(sql, 'overflow', now + 60000)).toBe(true);
    expect(changes()).toBe(before + 1);
  });
});
it('stores mailbox tables without secondary primary-key indexes and reads only heads for healthy phones', async () => {
  await runInDurableObject(relay, (_, state) => {
    const sql = state.storage.sql, now = Date.now();
    for (const table of ['mailbox', 'mailbox_envelopes', 'mailbox_failures']) {
      expect(sql.exec<{ sql: string }>('SELECT sql FROM sqlite_master WHERE name=?', table).one().sql).toContain('WITHOUT ROWID');
    }
    sql.exec('INSERT INTO mailbox(machine,phone,high,bytes) VALUES(?,?,10000,10000)', id, phone);
    sql.exec(`WITH RECURSIVE n(seq) AS (SELECT 1 UNION ALL SELECT seq+1 FROM n WHERE seq<10000)
      INSERT INTO mailbox_envelopes SELECT ?,?,seq,'YQ==',1,? FROM n`, id, phone, now);
    const heads = mailboxHeads(sql);
    expect(heads.toArray()).toEqual([{ machine: id, phone, bytes: 10000, at: now }]);
    expect(heads.rowsRead).toBeLessThan(10);
    const before = sql.exec<{ n: number }>('SELECT total_changes() AS n').one().n;
    expect(sweepMailbox(state.storage, now)).toBe(now + RETENTION);
    expect(sql.exec<{ n: number }>('SELECT total_changes() AS n').one().n).toBe(before);
  });
});
it('accounts bytes on put, retry, ack and size eviction and schedules no early retry sweep', async () => {
  const envelopes = [1, 2, 3].map(seq => ({ seq, data: 'YQ==' }));
  await post('put', { envelopes });
  const bytes = () => runInDurableObject(relay, (_, state) => state.storage.sql.exec<{ bytes: number }>('SELECT bytes FROM mailbox').one().bytes);
  expect(await bytes()).toBe(3);
  await post('put', { envelopes });
  expect(await bytes()).toBe(3);
  await runInDurableObject(relay, async (_, state) => {
    expect(await state.storage.getAlarm()).toBeGreaterThan(Date.now() + RETENTION - 10000);
  });
  await post('ack', { seq: 1 });
  expect(await bytes()).toBe(2);
  await runInDurableObject(relay, (_, state) => {
    state.storage.sql.exec('UPDATE mailbox_envelopes SET size=? WHERE seq=2', CAPACITY);
    state.storage.sql.exec('UPDATE mailbox SET bytes=?', CAPACITY + 1);
  });
  await post('put', { envelopes: [{ seq: 4, data: 'YQ==' }] });
  await runInDurableObject(relay, async (_, state) => {
    expect(await state.storage.getAlarm()).toBeLessThanOrEqual(Date.now() + 1000);
  });
  await runDurableObjectAlarm(relay);
  expect(await bytes()).toBe(2);
  expect(await (await post('list')).json()).toMatchObject({ high: 4, ack: 1, tombstones: [{ from: 2, to: 2 }], envelopes: [{ seq: 3, data: 'YQ==' }, { seq: 4, data: 'YQ==' }] });
});
it('expires prefixes across scan batches, updates bytes once and stops when empty', async () => {
  await runInDurableObject(relay, (_, state) => {
    const sql = state.storage.sql, now = Date.now();
    sql.exec('INSERT INTO mailbox(machine,phone,high,bytes) VALUES(?,?,260,260)', id, phone);
    sql.exec(`WITH RECURSIVE n(seq) AS (SELECT 1 UNION ALL SELECT seq+1 FROM n WHERE seq<260)
      INSERT INTO mailbox_envelopes SELECT ?,?,seq,'YQ==',1,? FROM n`, id, phone, now - RETENTION);
    expect(sweepMailbox(state.storage, now)).toBeUndefined();
    expect(sql.exec('SELECT ack,high,lost,bytes FROM mailbox').one()).toEqual({ ack: 0, high: 260, lost: 260, bytes: 0 });
    expect(sql.exec('SELECT * FROM mailbox_envelopes').toArray()).toEqual([]);
    const before = sql.exec<{ n: number }>('SELECT total_changes() AS n').one().n;
    expect(sweepMailbox(state.storage, now)).toBeUndefined();
    expect(sql.exec<{ n: number }>('SELECT total_changes() AS n').one().n).toBe(before);
  });
});
