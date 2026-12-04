import { Decompress } from 'fzstd';
import { MAX_PLAINTEXT } from './message';

// A standards-compliant raw-block zstd encoder: the existing dependency only
// decodes. Mac senders compress; phone senders can encode without a dependency.
export function compressRaw(data: Uint8Array): Uint8Array {
  const blocks = Math.max(1, Math.ceil(data.length / 131072));
  const out = new Uint8Array(9 + blocks * 3 + data.length);
  out.set([0x28, 0xb5, 0x2f, 0xfd, 0xa0]); // single segment, uint32 size
  new DataView(out.buffer).setUint32(5, data.length, true);
  let pos = 9;
  for (let i = 0; i < blocks; i++) {
    const chunk = data.subarray(i * 131072, (i + 1) * 131072);
    const header = chunk.length * 8 + Number(i === blocks - 1);
    out.set([header & 255, (header >>> 8) & 255, header >>> 16], pos);
    pos += 3; out.set(chunk, pos); pos += chunk.length;
  }
  return out;
}

// Check the frame before fzstd allocates its window. Accept exactly one frame,
// no dictionaries or skippable frames, with bounded window and declared size.
export function decompress(data: Uint8Array): Uint8Array {
  const fail = (): never => { throw new Error('mailbox: invalid compressed payload'); };
  if (data.length < 6 || data[0] !== 0x28 || data[1] !== 0xb5 || data[2] !== 0x2f || data[3] !== 0xfd) fail();
  const flag = data[4], single = (flag & 32) !== 0;
  if (flag & 0x1b) fail(); // dictionary, reserved and unused bits
  let pos = single ? 5 : 6;
  const sizeBytes = flag >>> 6 ? 2 ** (flag >>> 6) : Number(single);
  if (pos + sizeBytes > data.length) fail();
  let size = 0;
  for (let i = 0; i < sizeBytes; i++) size += data[pos++] * 2 ** (8 * i);
  if (sizeBytes === 2) size += 256;
  const windowBase = 2 ** (10 + (data[5] >>> 3));
  const window = single ? size : windowBase * (1 + (data[5] & 7) / 8);
  if (size > MAX_PLAINTEXT || window > MAX_PLAINTEXT) fail();
  let last = false;
  while (!last) {
    if (pos + 3 > data.length) fail();
    const header = data[pos] + data[pos + 1] * 256 + data[pos + 2] * 65536;
    pos += 3;
    last = (header & 1) !== 0;
    const type = (header >>> 1) & 3, length = header >>> 3;
    if (type === 3 || length > 131072) fail();
    pos += type === 1 ? 1 : length;
  }
  if (pos + ((flag & 4) ? 4 : 0) !== data.length) fail();
  const chunks: Uint8Array[] = [];
  let total = 0;
  const dec = new Decompress(chunk => {
    total += chunk.length;
    if (total > MAX_PLAINTEXT) fail();
    chunks.push(chunk);
  });
  dec.push(data, true);
  if (sizeBytes && total !== size) fail();
  const out = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) { out.set(chunk, offset); offset += chunk.length; }
  return out;
}
