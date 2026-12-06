import { MailboxPreferences } from './preferences';
import type { ComputerHistory } from '../history-cache';
import type { Database } from './database';
import { schema } from './database';
import { MAX_CIPHERTEXT, type Message } from './envelope';
import { base64 } from '@scure/base';

export interface Receipt { machine?: string; seq: number; end: number; data: string | null; opened: string | null }
export interface Batch { envelopes: { seq: number; data: string }[]; tombstones: { from: number; to: number }[]; ack: number; high: number }
export interface Cipher { unlock(): Promise<void>; encrypt(context: string, value: unknown): Promise<string>; decrypt<T>(context: string, value: string): Promise<T> }
export const sequence = (n: number) => Number.isSafeInteger(n) && n >= 0;
/** No keys, plaintext bodies, or network calls cross the SQLite boundary. */
export class MailboxStore {
  readonly preferences: MailboxPreferences;
  constructor(private db: Database, private cipher: Cipher) { this.preferences = new MailboxPreferences(db, cipher); }
  async initialize() { await this.db.execAsync(schema); }
  async position(machine: string) {
    return (await this.db.getFirstAsync<{ position: number }>('SELECT position FROM mailbox_position WHERE machine=?', machine))?.position ?? 0;
  }
  async save(machine: string, batch: Batch): Promise<number> {
    if (!sequence(batch.ack) || !sequence(batch.high) || batch.ack > batch.high ||
      !Array.isArray(batch.envelopes) || !Array.isArray(batch.tombstones) || batch.envelopes.length > 10) throw Error('Invalid mailbox batch');
    const rows: Receipt[] = batch.envelopes.map(e => {
      if (!sequence(e.seq) || !e.seq || e.seq > batch.high || typeof e.data !== 'string' || e.data.length > 43692) throw Error('Invalid mailbox envelope');
      const bytes = base64.decode(e.data);
      if (bytes.length < 48 || bytes.length > MAX_CIPHERTEXT || base64.encode(bytes) !== e.data) throw Error('Invalid mailbox envelope');
      return { seq: e.seq, end: e.seq, data: e.data, opened: null };
    });
    for (const t of batch.tombstones) {
      if (!sequence(t.from) || !t.from || !sequence(t.to) || t.to < t.from || t.to > batch.high) throw Error('Invalid mailbox tombstone');
      rows.push({ seq: t.from, end: t.to, data: null, opened: null });
    }
    rows.sort((a, b) => a.seq - b.seq);
    let position = 0;
    await this.db.withExclusiveTransactionAsync(async tx => {
      position = (await tx.getFirstAsync<{ position: number }>('SELECT position FROM mailbox_position WHERE machine=?', machine))?.position ?? 0;
      // A relay ack ahead of our durable receipt is data loss, never evidence of receipt.
      if (batch.ack > position) throw Error('Mailbox receipt is missing; delivery stopped');
      for (const r of rows) {
        if (r.end <= position) {
          const old = await tx.getFirstAsync<Receipt>('SELECT * FROM mailbox_receipt WHERE machine=? AND seq=?', machine, r.seq);
          if (r.data !== null && (!old || old.data !== r.data)) throw Error('Mailbox sequence conflict');
          continue;
        }
        if (r.seq !== position + 1) throw Error('Mailbox sequence gap; delivery stopped');
        await tx.runAsync('INSERT INTO mailbox_receipt(machine,seq,end,data,opened) VALUES(?,?,?,?,?)', machine, r.seq, r.end, r.data, null);
        position = r.end;
      }
      if (!rows.length && batch.high > position) throw Error('Mailbox sequence gap; delivery stopped');
      await tx.runAsync('INSERT OR REPLACE INTO mailbox_position(machine,position) VALUES(?,?)', machine, position);
    });
    return position;
  }
  async receipts(machine: string) {
    return this.db.getAllAsync<Receipt>('SELECT * FROM mailbox_receipt WHERE machine=? ORDER BY seq', machine);
  }
  async openSaved(machine: string, open: (seq: number, data: string) => Message[]) {
    await this.cipher.unlock();
    for (const r of await this.receipts(machine)) {
      if (r.data === null || r.opened !== null) continue;
      let messages: Message[];
      try { messages = open(r.seq, r.data); } catch { continue; }
      const body = await this.cipher.encrypt(`${machine}:${r.seq}`, messages);
      // Updating only an existing row prevents an unlock racing with unpair from resurrecting it.
      await this.db.runAsync('UPDATE mailbox_receipt SET opened=? WHERE machine=? AND seq=?', body, machine, r.seq);
    }
  }
  async messages(machine: string) {
    const rows = await this.db.getAllAsync<Receipt>('SELECT * FROM mailbox_receipt WHERE machine=? OR machine LIKE ? ORDER BY rowid', machine, `${machine}:%`);
    const result: { seq: number; end: number; messages: Message[] | null; unavailable: boolean; scope: string }[] = [];
    for (const r of rows) result.push({ seq: r.seq, end: r.end,
      scope: r.machine ?? machine, unavailable: r.data === null, messages: r.opened === null ? null : await this.cipher.decrypt<Message[]>(`${r.machine ?? machine}:${r.seq}`, r.opened) });
    return result;
  }
  async importFallback(machine: string, history: ComputerHistory) {
    const body = await this.cipher.encrypt(`${machine}:fallback`, history);
    await this.db.runAsync('INSERT OR IGNORE INTO mailbox_fallback(machine,body) VALUES(?,?)', machine, body);
  }
  async hasFallback(machine: string) {
    return !!(await this.db.getFirstAsync<{ body: string }>('SELECT body FROM mailbox_fallback WHERE machine=?', machine));
  }
  async fallback(machine: string) {
    const row = await this.db.getFirstAsync<{ body: string }>('SELECT body FROM mailbox_fallback WHERE machine=?', machine);
    return row ? this.cipher.decrypt<ComputerHistory>(`${machine}:fallback`, row.body) : undefined;
  }
  async forget(machine: string) {
    await this.preferences.idle();
    await this.db.withExclusiveTransactionAsync(async tx => {
      for (const table of ['mailbox_receipt', 'mailbox_position', 'mailbox_fallback', 'mailbox_preferences']) await tx.runAsync(`DELETE FROM ${table} WHERE machine=? OR machine LIKE ?`, machine, `${machine}:%`);
    });
  }
}
