export const hex = (bytes: ArrayBuffer) => Array.from(new Uint8Array(bytes),
  b => b.toString(16).padStart(2, '0')).join('');
export const random = () => hex(crypto.getRandomValues(new Uint8Array(32)).buffer);
export const digest = async (value: string) => hex(await crypto.subtle.digest(
  'SHA-256', new TextEncoder().encode(value)));
export async function authorized(secret: string, expected: string): Promise<boolean> {
  const actual = await digest(secret);
  // Both inputs are fixed-size hashes. Workers implements this in native code.
  return crypto.subtle.timingSafeEqual(new TextEncoder().encode(actual),
    new TextEncoder().encode(expected));
}
export const isHex = (s: unknown, size: number): s is string =>
  typeof s === 'string' && new RegExp(`^[a-f0-9]{${size}}$`).test(s);
export const reply = (status: number, data: unknown = {}) => Response.json(data,
  {status, headers: {'Cache-Control': 'no-store'}});

export async function boundedJSON(request: Request): Promise<Record<string, unknown>> {
  if (!request.body) throw new SyntaxError('body');
  const reader = request.body.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  try {
    for (;;) {
      const {done, value} = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > 4096) { await reader.cancel(); throw new RangeError('body'); }
      chunks.push(value);
    }
  } finally { reader.releaseLock(); }
  const bytes = new Uint8Array(size);
  let offset = 0;
  for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.byteLength; }
  const body: unknown = JSON.parse(new TextDecoder('utf-8', {fatal: true, ignoreBOM: true}).decode(bytes));
  if (!body || typeof body !== 'object' || Array.isArray(body)) throw new SyntaxError('body');
  return body as Record<string, unknown>;
}
