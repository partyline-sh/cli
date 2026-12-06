import { describe, expect, it } from 'vitest';
import { mergeChat } from '../src/runtime/client';
import type { ChatMessage } from '../src/runtime/types';

const msg = (computerId: string, seq: number, text = `m${seq}`): ChatMessage =>
  ({ id: `${computerId}:${seq}`, computerId, name: 'you', text, at: '', own: false, seq });

describe('mergeChat', () => {
  it('replaces this computer on a full update and keeps others', () => {
    const all = [msg('a', 1), msg('b', 5)];
    const out = mergeChat(all, 'a', false, [msg('a', 7)]);
    expect(out.map(c => `${c.computerId}${c.seq}`)).toEqual(['b5', 'a7']);
  });
  it('adds a delta to what the phone already has, without duplicates', () => {
    const all = [msg('a', 1), msg('a', 2), msg('b', 9)];
    const out = mergeChat(all, 'a', true, [msg('a', 2, 'again'), msg('a', 3)]);
    expect(out.filter(c => c.computerId === 'a').map(c => c.seq)).toEqual([1, 2, 3]);
    expect(out.some(c => c.computerId === 'b')).toBe(true);
  });
  it('keeps the newest 200', () => {
    const all = Array.from({ length: 200 }, (_, i) => msg('a', i + 1));
    const out = mergeChat(all, 'a', true, [msg('a', 201)]);
    expect(out.length).toBe(200);
    expect(out[0].seq).toBe(2);
    expect(out[199].seq).toBe(201);
  });
});

import { boundHistory } from '../src/runtime/history-cache';

describe('saved chat', () => {
  it('keeps each message number, so a restarted app can ask for only newer messages', () => {
    const id = '1'.repeat(32), at = new Date().toISOString();
    const saved = boundHistory({ version: 1, screens: [], chat: { receivedAt: Date.now(), messages: [
      { id: `${id}:41`, computerId: id, name: 'you', text: 'a', at, own: true, seq: 41, to: ['x'], note: false },
      { id: `${id}:42`, computerId: id, name: 'claude', text: 'b', at, own: false, seq: 42, note: true },
      { id: 'old', computerId: id, name: 'claude', text: 'no number', at, own: false },
    ] } }, id);
    expect(saved.chat?.messages.map(m => m.seq)).toEqual([41, 42, undefined]);
    expect(saved.chat?.messages[0].to).toEqual(['x']);
    expect(saved.chat?.messages[1].note).toBe(true);
  });
});
