import type { Database, SQL, Value } from './database';
/** All operations share one configured connection; no query can join another caller's transaction. */
export class SerializedSQLite implements Database {
  private pending: Promise<unknown> = Promise.resolve();
  constructor(private connection: SQL) {}
  private schedule<T>(operation: () => Promise<T>): Promise<T> {
    const result = this.pending.catch(() => {}).then(operation);
    this.pending = result;
    return result;
  }
  execAsync(sql: string) { return this.schedule(() => this.connection.execAsync(sql)); }
  runAsync(sql: string, ...values: Value[]) { return this.schedule(() => this.connection.runAsync(sql, ...values)); }
  getFirstAsync<T>(sql: string, ...values: Value[]) { return this.schedule(() => this.connection.getFirstAsync<T>(sql, ...values)); }
  getAllAsync<T>(sql: string, ...values: Value[]) { return this.schedule(() => this.connection.getAllAsync<T>(sql, ...values)); }
  withExclusiveTransactionAsync(operation: (transaction: SQL) => Promise<void>) {
    return this.schedule(async () => {
      await this.connection.execAsync('BEGIN IMMEDIATE');
      try { await operation(this.connection); await this.connection.execAsync('COMMIT'); }
      catch (error) {
        // SQLITE_FULL can roll back automatically. Preserve the original failure.
        try { await this.connection.execAsync('ROLLBACK'); } catch {}
        throw error;
      }
    });
  }
}
