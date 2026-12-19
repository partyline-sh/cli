import { hash } from './index';
import { clientAddress } from './client-address';
import { MailboxFailures } from './mailbox-limit';
import { CAPACITY, RETENTION, mailboxState, scheduleMailbox } from './mailbox-store';
const route = (v: unknown): v is string => typeof v === 'string' && /^[a-f0-9]{32}$/.test(v);
const sequence = (v: unknown): v is number => Number.isSafeInteger(v) && Number(v) >= 0;
const refuse = () => new Response('refused', { status: 403 });
type Envelope = { seq: number; data: string };
function envelopes(value: unknown): (Envelope & { size: number })[] | undefined {
  if (!Array.isArray(value) || !value.length || value.length > 128) return;
  const rows = [];
  for (const row of value) {
    if (!row || !sequence(row.seq) || row.seq === 0 || typeof row.data !== 'string' || row.data.length > 43692) return;
    try {
      const raw = atob(row.data);
      if (!raw.length || raw.length > 32768 || btoa(raw) !== row.data) return;
      rows.push({ seq: row.seq, data: row.data, size: raw.length });
    } catch { return; }
  }
  return rows;
}
// Separate HTTP surface: live connections never enter the mailbox path.
export async function mailbox(request: Request, storage: DurableObjectStorage, failures: MailboxFailures): Promise<Response> {
  const url = new URL(request.url);
  const path = url.pathname;
  if (url.protocol !== 'https:') return refuse();
  if (request.method !== 'POST' || !['put', 'list', 'ack', 'token'].some(p => path === `/mailbox/${p}`))
    return new Response('not found', { status: 404 });
  let headers = 0;
  for (const [key, value] of request.headers) headers += new TextEncoder().encode(key + ': ' + value + '\r\n').length;
  if (headers > 4096) return new Response('headers too large', { status: 431 });
  if (Number(request.headers.get('Content-Length')) > 524288)
    return new Response('too large', { status: 413 });
  const reader = request.body?.getReader();
  if (!reader) return refuse();
  const chunks: Uint8Array[] = [];
  let length = 0;
  while (true) {
    const part = await reader.read();
    if (part.done) break;
    length += part.value.length;
    if (length > 524288) { await reader.cancel(); return new Response('too large', { status: 413 }); }
    chunks.push(part.value);
  }
  let body;
  try {
    const bytes = new Uint8Array(length);
    let offset = 0;
    for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.length; }
    body = JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes));
  } catch { return refuse(); }
  if (!body || !route(body.id) || !route(body.phone) || typeof body.token !== 'string') return refuse();
  const sql = storage.sql;
  const bucket = await hash(clientAddress(request.headers.get("CF-Connecting-IP")));
  const now = Date.now();
  if (failures.limited(sql, bucket, now)) return new Response('token limit', { status: 429 });
  const digest = await hash(body.token);
  // Hashing yields; recheck the budget and credentials afterwards, before any mutation.
  if (failures.limited(sql, bucket, now)) return new Response('token limit', { status: 429 });
  const machine = path === '/mailbox/put' || path === '/mailbox/token';
  const valid = /^[a-f0-9]{64}$/.test(body.token) && (machine
    ? sql.exec('SELECT id FROM machines WHERE id=? AND hash=?', body.id, digest).toArray().length
    : sql.exec(`SELECT d.phone FROM devices d LEFT JOIN mailbox m ON m.machine=d.machine AND m.phone=d.phone
        WHERE d.machine=? AND d.phone=? AND (d.hash=? OR m.digest=?)`, body.id, body.phone, digest, digest).toArray().length);
  const device = sql.exec('SELECT phone FROM devices WHERE machine=? AND phone=?', body.id, body.phone).toArray().length;
  if (!valid) {
    if (!failures.record(sql, bucket, now)) return new Response('token limit', { status: 429 });
    if (failures.limited(sql, bucket, now)) await scheduleMailbox(storage, now + 60000);
    return refuse();
  }
  if (!device) return refuse();
  const state = mailboxState(sql, body.id, body.phone);
  if (path === '/mailbox/token') {
    if (typeof body.digest !== 'string' || (body.digest !== '' && !/^[a-f0-9]{64}$/.test(body.digest))) return refuse();
    sql.exec(`INSERT INTO mailbox(machine,phone,digest) VALUES(?,?,?) ON CONFLICT(machine,phone) DO UPDATE SET digest=excluded.digest WHERE mailbox.digest IS NOT excluded.digest`, body.id, body.phone, body.digest || null);
    return Response.json({ ok: true });
  }
  if (path === '/mailbox/list') {
    const after = body.after ?? state.ack;
    if (!sequence(after) || after > state.high) return refuse();
    const rows = sql.exec<Envelope>('SELECT seq,data FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq>? ORDER BY seq LIMIT 10', body.id, body.phone, after).toArray();
    return Response.json({ envelopes: rows, ack: state.ack, high: state.high,
      tombstones: state.lost > Math.max(state.ack, after) ? [{ from: Math.max(state.ack, after) + 1, to: state.lost }] : [] });
  }
  if (path === '/mailbox/ack') {
    if (!sequence(body.seq) || body.seq > state.high) return refuse();
    if (body.seq > state.ack) storage.transactionSync(() => {
      const removed = sql.exec<{ bytes: number }>('SELECT COALESCE(SUM(size),0) AS bytes FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq<=?', body.id, body.phone, body.seq).one().bytes;
      sql.exec('UPDATE mailbox SET ack=?,bytes=bytes-? WHERE machine=? AND phone=?', body.seq, removed, body.id, body.phone);
      sql.exec('DELETE FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq<=?', body.id, body.phone, body.seq);
    });
    return Response.json({ ack: Math.max(state.ack, body.seq) });
  }
  const rows = envelopes(body.envelopes);
  if (!rows) return refuse();
  let high = state.high;
  const fresh: (Envelope & { size: number })[] = [];
  for (const row of rows) {
    if (row.seq <= Math.max(state.ack, state.lost)) continue;
    if (row.seq <= high) {
      const old = fresh.find(candidate => candidate.seq === row.seq) ?? sql.exec<{ data: string }>('SELECT data FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq=?', body.id, body.phone, row.seq).toArray()[0];
      // Compare retained bytes; deleted positions were already accepted.
      if (!old || old.data !== row.data) return new Response('sequence conflict', { status: 409 });
    } else {
      if (row.seq !== high + 1) return new Response('sequence gap', { status: 409 });
      high = row.seq; fresh.push(row);
    }
  }
  const added = fresh.reduce((sum, row) => sum + row.size, 0);
  if (fresh.length) storage.transactionSync(() => {
    sql.exec(`INSERT INTO mailbox(machine,phone,high,bytes) VALUES(?,?,?,?) ON CONFLICT(machine,phone) DO UPDATE SET high=excluded.high,bytes=mailbox.bytes+excluded.bytes`, body.id, body.phone, high, added);
    for (let start = 0; start < fresh.length; start += 16) {
      const batch = fresh.slice(start, start + 16);
      sql.exec(`INSERT INTO mailbox_envelopes(machine,phone,seq,data,size,at) VALUES ${batch.map(() => '(?,?,?,?,?,?)').join(',')}`,
        ...batch.flatMap(row => [body.id, body.phone, row.seq, row.data, row.size, now]));
    }
  });
  if (fresh.length) await scheduleMailbox(storage, now + (state.bytes + added > CAPACITY ? 1000 : RETENTION));
  return Response.json({ high });
}
