import type { Database, SQL, Value } from '../src/runtime/mailbox/database';
import type { Receipt } from '../src/runtime/mailbox/store';
/** In-memory SQLite interface; rollback includes failures at commit. No native or disk access. */
export class MemoryDatabase implements Database {
  receipts = new Map<string, Receipt & { machine: string }>();
  positions = new Map<string, number>();
  preferences = new Map<string, string>();
  fallbacks = new Map<string, string>();
  failAt = 0;
  writes = 0;
  private serial: Promise<void> = Promise.resolve();
  async execAsync(_sql: string) {}
  private step() { if (++this.writes === this.failAt) throw Error('SQLITE_FULL: synthetic failure'); }
  async runAsync(sql: string, ...v: Value[]) {
    this.step();
    if (sql.startsWith('INSERT OR REPLACE INTO mailbox_preferences')) this.preferences.set(v[0] as string, v[1] as string);
    else if (sql.startsWith('DELETE FROM mailbox_preferences')) this.preferences.delete(v[0] as string);
    else if (sql.startsWith('INSERT INTO mailbox_receipt')) {
      const [machine, seq, end, data, opened] = v as [string, number, number, string | null, string | null];
      const key = `${machine}:${seq}`;
      if (this.receipts.has(key)) throw Error('Unique constraint');
      this.receipts.set(key, { machine, seq, end, data, opened });
    } else if (sql.startsWith('INSERT OR REPLACE INTO mailbox_position')) this.positions.set(v[0] as string, v[1] as number);
    else if (sql.startsWith('INSERT OR IGNORE INTO mailbox_fallback')) {
      if (!this.fallbacks.has(v[0] as string)) this.fallbacks.set(v[0] as string, v[1] as string);
    } else if (sql.startsWith('UPDATE mailbox_receipt SET opened=')) {
      const row = this.receipts.get(`${v[1]}:${v[2]}`);
      if (row) row.opened = v[0] as string;
    } else if (sql.startsWith('DELETE FROM mailbox_receipt')) {
      for (const [key, row] of this.receipts) if (row.machine === v[0] || v[1] && row.machine.startsWith(`${v[0]}:`)) this.receipts.delete(key);
    } else if (sql.startsWith('DELETE FROM mailbox_position')) { for (const key of this.positions.keys()) if (key === v[0] || v[1] && key.startsWith(`${v[0]}:`)) this.positions.delete(key); }
    else if (sql.startsWith('DELETE FROM mailbox_fallback')) { for (const key of this.fallbacks.keys()) if (key === v[0] || v[1] && key.startsWith(`${v[0]}:`)) this.fallbacks.delete(key); }
    else throw Error(`Unhandled SQL: ${sql}`);
  }
  async getFirstAsync<T>(sql: string, ...v: Value[]): Promise<T | null> {
    if (sql.startsWith('SELECT position')) return (this.positions.has(v[0] as string) ? { position: this.positions.get(v[0] as string) } : null) as T | null;
    if (sql.startsWith('SELECT body FROM mailbox_preferences')) return (this.preferences.has(v[0] as string) ? { body: this.preferences.get(v[0] as string) } : null) as T | null;
    if (sql.startsWith('SELECT body')) return (this.fallbacks.has(v[0] as string) ? { body: this.fallbacks.get(v[0] as string) } : null) as T | null;
    if (sql.startsWith('SELECT * FROM mailbox_receipt')) return (this.receipts.get(`${v[0]}:${v[1]}`) ?? null) as T | null;
    throw Error(`Unhandled SQL: ${sql}`);
  }
  async getAllAsync<T>(sql: string, ...v: Value[]): Promise<T[]> {
    return [...this.receipts.values()].filter(row => row.machine === v[0] || sql.includes(' OR ') && row.machine.startsWith(`${v[0]}:`)).sort((a, b) => sql.includes('rowid') ? 0 : a.seq - b.seq).map(row => ({ ...row })) as T[];
  }
  withExclusiveTransactionAsync(operation: (transaction: SQL) => Promise<void>) {
    const next = this.serial.catch(() => {}).then(async () => {
      const receipts = structuredClone(this.receipts), positions = new Map(this.positions), fallbacks = new Map(this.fallbacks), preferences = new Map(this.preferences);
      try { await operation(this); this.step(); }
      catch (error) { this.receipts = receipts; this.positions = positions; this.fallbacks = fallbacks; this.preferences = preferences; throw error; }
    });
    this.serial = next; return next;
  }
}
