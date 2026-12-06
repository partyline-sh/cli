import { expect, it, vi } from 'vitest';
import { SerializedSQLite } from '../src/runtime/mailbox/sqlite';
import type { SQL } from '../src/runtime/mailbox/database';
it('keeps reads and other writers outside a transaction on the configured connection', async () => {
  const events: string[] = [];
  let release!: () => void;
  const gate = new Promise<void>(resolve => { release = resolve; });
  const connection: SQL = { execAsync: async sql => { events.push(sql); },
    runAsync: async sql => { events.push(sql); }, getFirstAsync: async sql => { events.push(sql); return null; }, getAllAsync: async () => [] };
  const db = new SerializedSQLite(connection);
  const transaction = db.withExclusiveTransactionAsync(async tx => { await tx.runAsync('receipt'); await gate; await tx.runAsync('position'); });
  const read = db.getFirstAsync('read'), other = db.runAsync('other computer');
  await vi.waitFor(() => expect(events).toEqual(['BEGIN IMMEDIATE', 'receipt']));
  release(); await Promise.all([transaction, read, other]);
  expect(events).toEqual(['BEGIN IMMEDIATE', 'receipt', 'position', 'COMMIT', 'read', 'other computer']);
});
it('rolls back statement and commit failures and accepts a retry', async () => {
  for (const fail of ['receipt', 'COMMIT']) {
    const events: string[] = []; let failed = false;
    const run = async (sql: string) => { events.push(sql); if (!failed && sql === fail) { failed = true; throw Error('full'); } };
    const db = new SerializedSQLite({ execAsync: run, runAsync: run, getFirstAsync: async () => null, getAllAsync: async () => [] });
    await expect(db.withExclusiveTransactionAsync(tx => tx.runAsync('receipt').then(() => {}))).rejects.toThrow('full');
    expect(events.at(-1)).toBe('ROLLBACK');
    await db.withExclusiveTransactionAsync(tx => tx.runAsync('receipt').then(() => {}));
    expect(events.slice(-3)).toEqual(['BEGIN IMMEDIATE', 'receipt', 'COMMIT']);
  }
});
