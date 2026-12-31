// Only ciphertext and routing/retention metadata belong in these tables.
export const RETENTION = 30 * 86_400_000;
export const CAPACITY = 100_000_000;
export function initMailbox(sql: SqlStorage): void {
  sql.exec(`CREATE TABLE IF NOT EXISTS mailbox (
    machine TEXT, phone TEXT, ack INTEGER NOT NULL DEFAULT 0,
    high INTEGER NOT NULL DEFAULT 0, lost INTEGER NOT NULL DEFAULT 0, digest TEXT,
    bytes INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(machine, phone)) WITHOUT ROWID;
    CREATE TABLE IF NOT EXISTS mailbox_envelopes (
    machine TEXT, phone TEXT, seq INTEGER, data TEXT NOT NULL, size INTEGER NOT NULL,
    at INTEGER NOT NULL, PRIMARY KEY(machine, phone, seq)) WITHOUT ROWID;
    CREATE TABLE IF NOT EXISTS mailbox_failures (id TEXT PRIMARY KEY, until INTEGER, count INTEGER) WITHOUT ROWID;`);
}
export function revokeMailbox(sql: SqlStorage, machine: string, phone: string): void {
  sql.exec('DELETE FROM mailbox_envelopes WHERE machine=? AND phone=?', machine, phone);
  sql.exec('DELETE FROM mailbox WHERE machine=? AND phone=?', machine, phone);
}
export type MailboxState = { ack: number; high: number; lost: number; bytes: number };
export function mailboxState(sql: SqlStorage, machine: string, phone: string): MailboxState {
  return sql.exec<MailboxState>('SELECT ack,high,lost,bytes FROM mailbox WHERE machine=? AND phone=?', machine, phone).toArray()[0]
    ?? { ack: 0, high: 0, lost: 0, bytes: 0 };
}
// One primary-key lookup per phone, independent of its envelope count.
export function mailboxHeads(sql: SqlStorage) {
  return sql.exec<{ machine: string; phone: string; bytes: number; at: number }>(
    `SELECT m.machine,m.phone,m.bytes,e.at FROM mailbox m JOIN mailbox_envelopes e
     ON e.machine=m.machine AND e.phone=m.phone AND e.seq=(
       SELECT seq FROM mailbox_envelopes WHERE machine=m.machine AND phone=m.phone ORDER BY seq LIMIT 1)`);
}
// Eviction always removes a prefix, so a single durable range records every loss.
export function sweepMailbox(storage: DurableObjectStorage, now = Date.now()): number | undefined {
  const sql = storage.sql;
  let next = Infinity;
  storage.transactionSync(() => {
    for (const head of mailboxHeads(sql).toArray()) {
      const { machine, phone } = head;
      let bytes = head.bytes, at = head.at, lost = 0;
      // Healthy mailboxes never scan their envelopes. Only due prefixes are read.
      while (bytes > CAPACITY || at <= now - RETENTION) {
        const rows = sql.exec<{ seq: number; size: number; at: number }>(
          'SELECT seq,size,at FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq>? ORDER BY seq LIMIT 128',
          machine, phone, lost).toArray();
        if (!rows.length) { at = Infinity; break; }
        for (const row of rows) {
          at = row.at;
          if (bytes <= CAPACITY && at > now - RETENTION) break;
          bytes -= row.size; lost = row.seq;
        }
      }
      if (lost) {
        sql.exec('UPDATE mailbox SET lost=MAX(lost,?),bytes=? WHERE machine=? AND phone=?', lost, bytes, machine, phone);
        sql.exec('DELETE FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq<=?', machine, phone, lost);
        at = sql.exec<{ at: number }>('SELECT at FROM mailbox_envelopes WHERE machine=? AND phone=? ORDER BY seq LIMIT 1', machine, phone).toArray()[0]?.at ?? Infinity;
      }
      next = Math.min(next, at + RETENTION);
    }
    sql.exec('DELETE FROM mailbox_failures WHERE until<=?', now);
  });
  const until = sql.exec<{ at: number | null }>('SELECT MIN(until) AS at FROM mailbox_failures').one().at;
  next = Math.min(next, until ?? Infinity);
  return Number.isFinite(next) ? next : undefined;
}
export async function scheduleMailbox(storage: DurableObjectStorage, when: number): Promise<void> {
  const alarm = await storage.getAlarm();
  if (alarm === null || alarm > when) await storage.setAlarm(when);
}
