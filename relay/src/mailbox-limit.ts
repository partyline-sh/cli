// Partial budgets are bounded and ephemeral; only a reached limit is persisted.
export class MailboxFailures {
  private readonly buckets = new Map<string, { until: number; count: number }>();
  limited(sql: SqlStorage, id: string, now: number): boolean {
    return sql.exec('SELECT id FROM mailbox_failures WHERE id=? AND until>?', id, now).toArray().length > 0;
  }
  record(sql: SqlStorage, id: string, now: number): boolean {
    for (const [key, value] of this.buckets) if (value.until <= now) this.buckets.delete(key);
    let bucket = this.buckets.get(id);
    if (!bucket) {
      if (this.buckets.size >= 256) return false;
      bucket = { until: now + 60000, count: 0 };
      this.buckets.set(id, bucket);
    }
    if (++bucket.count === 32) {
      sql.exec(`INSERT INTO mailbox_failures VALUES(?,?,32) ON CONFLICT(id) DO UPDATE SET until=excluded.until,count=32`, id, bucket.until);
    }
    return true;
  }
}
