import type { Tool, Transcript, TranscriptEntry } from './types';

export interface TranscriptWindow {
  conversation: string;
  total: number;
  epoch: string;
  version: number;
  baseVersion?: number;
  mode: 'page' | 'tail' | 'delta';
  entries: TranscriptEntry[];
}
const nonnegative = (v: unknown): v is number => typeof v === 'number' && Number.isSafeInteger(v) && v >= 0;
const object = (v: unknown): Record<string, unknown> => v && typeof v === 'object' ? v as Record<string, unknown> : {};

export function readWindow(value: unknown, page = false): TranscriptWindow | undefined {
  const r = object(value);
  const mode = page ? 'page' : r.mode;
  if (mode !== 'delta' && mode !== 'tail' && !(page && mode === 'page')) return;
  if (typeof r.conversation !== 'string' || !r.conversation || r.conversation.length > 256 ||
      typeof r.epoch !== 'string' || !r.epoch || r.epoch.length > 256 || !nonnegative(r.version) ||
      !nonnegative(r.total) || !Array.isArray(r.entries) || r.entries.length > r.total) return;
  const entries: TranscriptEntry[] = [];
  let last = -1;
  for (const raw of r.entries) {
    const e = object(raw);
    if ((e.role !== 'assistant' && e.role !== 'user') || (e.text !== undefined && typeof e.text !== 'string') ||
        (e.tools != null && !Array.isArray(e.tools))) return;
    const tools: Tool[] = [];
    for (const rawTool of e.tools ?? []) {
      const t = object(rawTool);
      if (typeof t.name !== 'string') return;
      tools.push({name: t.name, target: typeof t.target === 'string' ? t.target : undefined,
        status: t.status === 'ok' || t.status === 'error' || t.status === 'running' ? t.status : undefined});
    }
    const index = e.index;
    if (!nonnegative(index) || index >= r.total || index <= last || mode !== 'delta' && last >= 0 && index !== last + 1) return;
    last = index;
    entries.push({index, id: r.conversation + ':' + index, role: e.role, text: e.text ?? '', tools, truncated: e.truncated === true || undefined});
  }
  if (mode === 'tail' && last !== r.total - 1) return;
  return {conversation: r.conversation, epoch: r.epoch, version: r.version, total: r.total, mode,
    baseVersion: nonnegative(r.baseVersion) ? r.baseVersion : undefined, entries};
}

// Live rows own their current contents. A delayed page may fill holes, but
// cannot undo an edit already received on the subscription.
export function mergeWindow(previous: Transcript | undefined, incoming: TranscriptWindow): readonly TranscriptEntry[] {
  if (incoming.mode === 'delta' && !incoming.entries.length && previous?.conversation === incoming.conversation &&
      previous.total === incoming.total) return previous.entries;
  // The usual edit/append needs one array copy and a direct index lookup.
  const current = previous?.entries;
  const first = current?.[0]?.index;
  if (incoming.mode === 'delta' && previous?.conversation === incoming.conversation && current && first !== undefined &&
      first + current.length === previous.total && incoming.total >= previous.total) {
    let updated: TranscriptEntry[] | undefined;
    let next = first + current.length;
    for (const row of incoming.entries) {
      const i = row.index!;
      if (i < first) continue;
      if (i > next) break;
      updated ??= current.slice();
      updated[i - first] = row;
      if (i === next) next++;
    }
    if (next === incoming.total) return updated ?? current;
  }
  const rows = new Map<number, TranscriptEntry>();
  if (previous?.conversation === incoming.conversation) {
    for (const row of previous.entries) if (row.index !== undefined && (incoming.mode === 'page' || row.index < incoming.total)) rows.set(row.index, row);
  }
  for (const row of incoming.entries) {
    if (incoming.mode === 'delta' && row.index! < (previous?.entries[0]?.index ?? 0)) continue;
    const old = rows.get(row.index!);
    if (!old || incoming.mode !== 'page' && (old.truncated !== row.truncated || old.text !== row.text || old.role !== row.role || JSON.stringify(old.tools) !== JSON.stringify(row.tools)))
      rows.set(row.index!, row);
  }
  return Array.from(rows.values()).sort((a, b) => a.index! - b.index!);
}

// Fetch backwards from the latest island of rows until it meets saved history.
export function historyGap(entries: readonly TranscriptEntry[]): number | undefined {
  for (let i = entries.length - 1; i > 0; i--) {
    const index = entries[i].index;
    if (index !== undefined && entries[i - 1].index !== index - 1) return index;
  }
}
