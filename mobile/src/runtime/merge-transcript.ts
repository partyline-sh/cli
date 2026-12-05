import type { TranscriptEntry } from './types';

// Hosts send a rolling window. Preserve row identity when that window advances or
// when the assistant extends its last message. Repeated turns remain separate.
export function mergeTranscript(previous: readonly TranscriptEntry[], incoming: TranscriptEntry[]): TranscriptEntry[] {
  const old = previous.map(e => JSON.stringify(e.tools));
  const fresh = incoming.map(e => JSON.stringify(e.tools));
  function matches(i: number, j: number) {
    const a = previous[i], b = incoming[j];
    if (a.role !== b.role) return false;
    if (a.text === b.text && old[i] === fresh[j]) return true;
    if (a.role !== 'assistant') return false;
    if (a.text === b.text && a.tools.length && a.tools.length === b.tools.length &&
        a.tools.every((t, k) => t.name === b.tools[k].name && t.target === b.tools[k].target)) return true;
    return i === previous.length - 1 && !!a.text && b.text.startsWith(a.text);
  }
  let offset = previous.length;
  let best = 0;
  for (let d = 1 - incoming.length; d < previous.length; d++) {
    const start = Math.max(0, d), end = Math.min(previous.length, d + incoming.length);
    if (end - start <= best) continue;
    let i = start;
    while (i < end && matches(i, i - d)) i++;
    if (i === end) { offset = d; best = end - start; }
  }
  const result = previous.slice();
  // Pending phone sends anchor to these IDs across refreshes. Never reuse
  // an ID that belonged to a turn which left the rolling window.
  function unique(entry: TranscriptEntry) {
    return { ...entry, id: crypto.randomUUID() };
  }
  // A cleared or compacted conversation can have no common turns.
  if (!best) return incoming.slice(-400).map(unique);
  const prefix: TranscriptEntry[] = [];
  for (let j = 0; j < incoming.length; j++) {
    const i = offset + j, entry = incoming[j];
    if (i < 0) prefix.push(unique(entry));
    else if (i >= previous.length) result.push(unique(entry));
    else if (previous[i].text !== entry.text || old[i] !== fresh[j] || previous[i].truncated !== entry.truncated)
      result[i] = { ...entry, id: previous[i].id };
  }
  return [...prefix, ...result].slice(-400);
}
