import { HandshakeState } from '../protocol/noise';
import { decoder, encoder, encode, type Message } from './message';
import { compressRaw, decompress } from './zstd';

export { split, join, type Message } from './message';
export const MAX_CIPHERTEXT = 32 * 1024;
export interface Context { machine: string; route: string; sequence: bigint }

export function prologue(context: Context): Uint8Array {
  const prefix = encoder.encode('partyline-mailbox-v1');
  const fields = [context.machine, context.route].map(s => {
    if (typeof s !== 'string') throw new Error('mailbox: invalid context');
    const b = encoder.encode(s);
    if (!b.length || b.length > 4096 || decoder.decode(b) !== s) throw new Error('mailbox: invalid context');
    return b;
  });
  if (typeof context.sequence !== 'bigint' || context.sequence < 1n || context.sequence > (1n << 64n) - 1n) throw new Error('mailbox: invalid sequence');
  const out = new Uint8Array(prefix.length + 8 + fields[0].length + fields[1].length + 8);
  const view = new DataView(out.buffer);
  out.set(prefix);
  let offset = prefix.length;
  for (const b of fields) {
    view.setUint32(offset, b.length, false); offset += 4;
    out.set(b, offset); offset += b.length;
  }
  view.setBigUint64(offset, context.sequence, false);
  return out;
}

export function seal(context: Context, machinePrivate: Uint8Array, phonePublic: Uint8Array, messages: Message[]): Uint8Array {
  const compressed = compressRaw(encode(messages));
  if (compressed.length + 48 > MAX_CIPHERTEXT) throw new Error('mailbox: split required');
  return new HandshakeState({ pattern: 'K', initiator: true, staticPrivate: machinePrivate,
    peerStatic: phonePublic, prologue: prologue(context) }).writeMessage(compressed);
}

export function open(context: Context, phonePrivate: Uint8Array, machinePublic: Uint8Array, ciphertext: Uint8Array): Message[] {
  if (ciphertext.length < 48 || ciphertext.length > MAX_CIPHERTEXT) throw new Error('mailbox: invalid envelope size');
  const compressed = new HandshakeState({ pattern: 'K', initiator: false, staticPrivate: phonePrivate,
    peerStatic: machinePublic, prologue: prologue(context) }).readMessage(ciphertext);
  let messages: unknown;
  try { messages = JSON.parse(decoder.decode(decompress(compressed))); }
  catch { throw new Error('mailbox: invalid payload'); } // JSON parser errors can contain plaintext.
  // encode applies the same schema and size checks as sending.
  encode(messages as Message[]);
  return messages as Message[];
}
