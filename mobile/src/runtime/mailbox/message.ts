import { sha256 } from '@noble/hashes/sha256';
import { bytesToHex } from '@noble/hashes/utils';

export const MAX_PLAINTEXT = 8 * 1024 * 1024;
export const MAX_PARTS = 4096;
export const encoder = new TextEncoder();
export const decoder = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true });
export interface Message {
  v: 1;
  conversation: string;
  id: string;
  rev: number;
  at: string;
  kind: 'chat' | 'user' | 'agent' | 'gap';
  engine?: string;
  title?: string;
  text: string;
  part?: { index: number; total: number; sha256: string };
}
export function validate(value: unknown): asserts value is Message {
  if (!value || typeof value !== 'object') throw new Error('mailbox: invalid message');
  const m = value as Message;
  if (Object.keys(m).some(k => !['v', 'conversation', 'id', 'rev', 'at', 'kind', 'engine', 'title', 'text', 'part'].includes(k))) throw new Error('mailbox: unknown field');
  if (m.v !== 1 || !Number.isSafeInteger(m.rev) || m.rev < 0 || !['chat', 'user', 'agent', 'gap'].includes(m.kind)) throw new Error('mailbox: invalid message');
  for (const key of ['conversation', 'id', 'at', 'text', 'engine', 'title'] as const) {
    const s = m[key];
    if (s === undefined && (key === 'engine' || key === 'title')) continue;
    if (typeof s !== 'string' || encoder.encode(s).length > MAX_PLAINTEXT || decoder.decode(encoder.encode(s)) !== s) throw new Error('mailbox: invalid string');
    if (['conversation', 'id', 'at'].includes(key) && !s) throw new Error('mailbox: empty identifier');
  }
  if (m.part !== undefined) {
    const p = m.part;
    if (!p || Object.keys(p).some(k => !['index', 'total', 'sha256'].includes(k)) || !Number.isInteger(p.index) || !Number.isInteger(p.total) || p.index < 1 || p.total < 2 || p.index > p.total || p.total > MAX_PARTS || typeof p.sha256 !== 'string' || !/^[0-9a-f]{64}$/.test(p.sha256)) throw new Error('mailbox: invalid part');
  }
}
export function encode(messages: Message[]): Uint8Array {
  if (!Array.isArray(messages) || !messages.length) throw new Error('mailbox: empty batch');
  messages.forEach(validate);
  const b = encoder.encode(JSON.stringify(messages));
  if (b.length > MAX_PLAINTEXT) throw new Error('mailbox: oversized batch');
  return b;
}
const digest = (text: string) => bytesToHex(sha256(encoder.encode(text)));

export function split(message: Message): Message[] {
  validate(message);
  if (message.part) throw new Error('mailbox: already split');
  if (encoder.encode(JSON.stringify([message])).length <= 32000) return [{ ...message }];
  const out: Message[] = [];
  const hash = digest(message.text);
  let text = message.text;
  while (text.length) {
    let lo = 0, hi = Math.min(text.length, 32000);
    const part = { index: MAX_PARTS, total: MAX_PARTS, sha256: hash };
    while (lo < hi) {
      const mid = Math.ceil((lo + hi) / 2);
      if (encoder.encode(JSON.stringify([{ ...message, text: text.slice(0, mid), part }])).length <= 32000) lo = mid;
      else hi = mid - 1;
    }
    if (lo < text.length && text.charCodeAt(lo) >= 0xdc00 && text.charCodeAt(lo) <= 0xdfff) lo--;
    if (!lo || out.length === MAX_PARTS) throw new Error('mailbox: message cannot be split');
    out.push({ ...message, text: text.slice(0, lo), part });
    text = text.slice(lo);
  }
  if (out.length < 2) throw new Error('mailbox: metadata too large');
  return out.map((m, i) => ({ ...m, part: { index: i + 1, total: out.length, sha256: hash } }));
}

export function join(parts: Message[]): Message {
  if (!parts.length) throw new Error('mailbox: missing parts');
  parts.forEach(validate);
  const first = parts[0];
  if (!first.part) {
    if (parts.length !== 1) throw new Error('mailbox: unexpected parts');
    return { ...first };
  }
  if (first.part.total !== parts.length) throw new Error('mailbox: missing parts');
  const { part, text: _text, ...base } = first;
  let text = '';
  let size = 0;
  for (const [i, m] of parts.entries()) {
    if (!m.part || m.part.index !== i + 1 || m.part.total !== parts.length || m.part.sha256 !== part.sha256 ||
      (['v', 'conversation', 'id', 'rev', 'at', 'kind', 'engine', 'title'] as const).some(k => m[k] !== first[k])) throw new Error('mailbox: mismatched parts');
    size += encoder.encode(m.text).length;
    if (size > MAX_PLAINTEXT) throw new Error('mailbox: oversized message');
    text += m.text;
  }
  if (digest(text) !== part.sha256) throw new Error('mailbox: truncated or changed text');
  return { ...base, text };
}
