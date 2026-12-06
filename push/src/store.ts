import { DurableObject } from 'cloudflare:workers';
import { authorized, digest, random, reply } from './security';
import { Providers, type Provider, type ProviderName } from './providers';
const HOUR = 3_600_000;
type Registration = {handle: string; provider: ProviderName; token: string; secret: string};

export class PushStore extends DurableObject<Env> {
  // Interface boundary permits hermetic provider tests; never supplied by an HTTP caller.
  provider: Provider;
  constructor(ctx: DurableObjectState, env: Env) {
    super(ctx, env);
    this.provider = new Providers(env);
    ctx.storage.sql.exec(`CREATE TABLE IF NOT EXISTS registrations (
      handle TEXT PRIMARY KEY, provider TEXT NOT NULL, token TEXT NOT NULL,
      secret TEXT NOT NULL, UNIQUE(provider, token));
      CREATE TABLE IF NOT EXISTS attempts (at INTEGER NOT NULL);
      CREATE TABLE IF NOT EXISTS alerts (phone TEXT NOT NULL, conversation TEXT NOT NULL, at INTEGER NOT NULL);
      CREATE INDEX IF NOT EXISTS alerts_at ON alerts(at);
      CREATE INDEX IF NOT EXISTS alerts_phone ON alerts(phone, at);`);
  }
  async allowRegistration(): Promise<boolean> {
    const now = Date.now();
    const allowed = this.ctx.storage.transactionSync(() => {
      this.ctx.storage.sql.exec('DELETE FROM attempts WHERE at <= ?', now - HOUR);
      if (this.ctx.storage.sql.exec<{n: number}>('SELECT COUNT(*) AS n FROM attempts').one().n >= 10) return false;
      this.ctx.storage.sql.exec('INSERT INTO attempts VALUES(?)', now);
      return true;
    });
    await this.scheduleCleanup();
    return allowed;
  }
  async register(shard: string, provider: ProviderName, token: string): Promise<Response> {
    const secret = random(), hash = await digest(secret), handle = shard + random();
    const inserted = this.ctx.storage.transactionSync(() => {
      if (this.ctx.storage.sql.exec('SELECT handle FROM registrations WHERE provider=? AND token=?', provider, token).toArray().length) return false;
      this.ctx.storage.sql.exec('INSERT INTO registrations VALUES(?,?,?,?)', handle, provider, token, hash);
      return true;
    });
    return inserted ? reply(201, {handle, secret}) : reply(409);
  }
  private async authenticate(handle: string, secret: string): Promise<Registration | undefined> {
    const row = this.ctx.storage.sql.exec<Registration>('SELECT * FROM registrations WHERE handle=?', handle).toArray()[0];
    // Run the same native comparison even for a missing registration.
    const valid = await authorized(secret, row?.secret ?? '0'.repeat(64));
    return valid ? row : undefined;
  }
  async remove(handle: string, secret: string): Promise<Response> {
    const row = await this.authenticate(handle, secret);
    if (!row) return reply(401);
    this.erase(handle);
    return reply(200);
  }
  private erase(handle: string): void {
    this.ctx.storage.transactionSync(() => {
      this.ctx.storage.sql.exec('DELETE FROM registrations WHERE handle=?', handle);
    });
  }
  async send(handle: string, secret: string, conversation: string): Promise<Response> {
    const row = await this.authenticate(handle, secret);
    if (!row) return reply(401);
    const phone = await digest(row.provider + ':' + row.token);
    const now = Date.now();
    const status = this.ctx.storage.transactionSync(() => {
      if (!this.ctx.storage.sql.exec('SELECT handle FROM registrations WHERE handle=?', handle).toArray().length) return 401;
      this.ctx.storage.sql.exec('DELETE FROM alerts WHERE at <= ?', now - HOUR);
      const alerts = this.ctx.storage.sql.exec<{conversation: string; at: number}>(
        'SELECT conversation,at FROM alerts WHERE phone=?', phone).toArray();
      if (alerts.length >= 60 || alerts.some(a => a.conversation === conversation && now - a.at < 60_000)) return 429;
      this.ctx.storage.sql.exec('INSERT INTO alerts VALUES(?,?,?)', phone, conversation, now);
      return 200;
    });
    if (status !== 200) return reply(status);
    // Persist the reservation before external I/O. Failed/uncertain attempts consume quota.
    await this.scheduleCleanup();
    let result;
    try { result = await this.provider.send(row.provider, row.token); } catch { result = 'retry'; }
    if (result === 'dead') { this.erase(handle); return reply(410); }
    return reply(result === 'sent' ? 200 : 503);
  }
  private async scheduleCleanup(): Promise<void> {
    const next = this.ctx.storage.sql.exec<{at: number | null}>(
      'SELECT MIN(at) AS at FROM (SELECT at FROM attempts UNION ALL SELECT at FROM alerts)').one().at;
    if (next !== null) await this.ctx.storage.setAlarm(next + HOUR);
  }
  async alarm(): Promise<void> {
    const cutoff = Date.now() - HOUR;
    this.ctx.storage.sql.exec('DELETE FROM alerts WHERE at <= ?', cutoff);
    this.ctx.storage.sql.exec('DELETE FROM attempts WHERE at <= ?', cutoff);
    await this.scheduleCleanup();
  }
}
