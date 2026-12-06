export type Value = string | number | null;
export interface SQL {
  execAsync(sql: string): Promise<void>;
  runAsync(sql: string, ...values: Value[]): Promise<unknown>;
  getFirstAsync<T>(sql: string, ...values: Value[]): Promise<T | null>;
  getAllAsync<T>(sql: string, ...values: Value[]): Promise<T[]>;
}
export interface Database extends SQL {
  withExclusiveTransactionAsync(operation: (transaction: SQL) => Promise<void>): Promise<void>;
}
export const schema = `PRAGMA journal_mode = DELETE;
PRAGMA synchronous = FULL;
PRAGMA temp_store = MEMORY;
PRAGMA secure_delete = ON;
CREATE TABLE IF NOT EXISTS mailbox_position (machine TEXT PRIMARY KEY, position INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS mailbox_receipt (
 machine TEXT NOT NULL, seq INTEGER NOT NULL, end INTEGER NOT NULL,
 data TEXT, opened TEXT, PRIMARY KEY(machine, seq));
CREATE TABLE IF NOT EXISTS mailbox_preferences (machine TEXT PRIMARY KEY, body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS mailbox_fallback (machine TEXT PRIMARY KEY, body TEXT NOT NULL);`;
