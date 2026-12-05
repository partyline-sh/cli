import { readInputFeedback } from './input-feedback';
import type { Delivery, PaneSnapshot, TranscriptEntry } from './types';

/** Engine-specific capabilities belong here, never in the shared screen. */
export function agentSessionAdapter(engine: string) {
  return { transcriptReader: engine === 'claude' || engine === 'codex' };
}
export type AgentSessionAdapter = ReturnType<typeof agentSessionAdapter>;
const promptText = (text: string) => text.replace(/\r\n/g, '\n').trim();
const matches = (entry: TranscriptEntry, text: string) => entry.role === 'user' && promptText(entry.text) === promptText(text);

export function promptBaseline(snapshot: PaneSnapshot | undefined, text: string, deliveries: readonly Delivery[] = []): number | undefined {
  if (!snapshot?.transcriptSupported || !snapshot.transcript || snapshot.stale) return;
  let count = snapshot.transcript.entries.filter(entry => matches(entry, text)).length;
  // A second identical prompt may be sent before its first transcript echo arrives.
  for (const delivery of deliveries) {
    if (!['waiting', 'confirmed', 'unknown'].includes(delivery.status) || !delivery.prompt || delivery.prompt.previousMatches === undefined) continue;
    if (promptText(delivery.prompt.text) === promptText(text)) count = Math.max(count, delivery.prompt.previousMatches + 1);
  }
  return count;
}

function promptIndex(entries: readonly TranscriptEntry[], prompt: NonNullable<Delivery['prompt']>): number {
  if (prompt.previousMatches === undefined) return -1;
  let occurrence = 0;
  return entries.findIndex(entry => matches(entry, prompt.text) && occurrence++ === prompt.previousMatches);
}

/** Only native conversation data is attributed to an assistant; never parse its terminal screen. */
export function simpleConversation(adapter: AgentSessionAdapter, snapshot: PaneSnapshot | undefined, deliveries: readonly Delivery[]) {
  const native = snapshot?.transcriptSupported ? snapshot.transcript?.entries : undefined;
  const history = native ?? [];
  const pending = new Map<number, TranscriptEntry[]>();
  let next = 0;
  for (const delivery of deliveries) {
    if (delivery.status !== 'confirmed' || !delivery.prompt) continue;
    // Restored receipts have no position in the current transcript.
    if (adapter.transcriptReader && delivery.echoAfter === undefined) continue;
    const anchor = history.findIndex(entry => entry.id === delivery.echoAfter);
    if (delivery.echoAfter != null && anchor < 0 && native) continue;
    const start = Math.max(next, anchor + 1);
    const echo = history.findIndex((entry, i) => i >= start && matches(entry, delivery.prompt!.text));
    if (echo >= 0) {
      next = echo + 1;
      continue;
    }
    // An unanchored prompt can be shown while loading, but its position
    // relative to a nonempty host transcript is unknown.
    if (adapter.transcriptReader && history.length && anchor < 0) continue;
    const rows = pending.get(start) ?? [];
    rows.push({ id: `sent:${delivery.id}`, role: 'user', text: delivery.prompt.text, tools: [] });
    pending.set(start, rows);
  }
  const notice = native ? undefined : adapter.transcriptReader
    ? 'Waiting for the conversation…'
    : 'This engine does not provide reply history.';
  if (!pending.size) return {entries: history, notice};
  const entries: TranscriptEntry[] = [];
  for (let i = 0; i <= history.length; i++) {
    entries.push(...(pending.get(i) ?? []));
    if (i < history.length) entries.push(history[i]);
  }
  return { entries, notice };
}

/** A fast response can be observed without ever seeing the agent's working state. */
export function agentDeliveryLabel(adapter: AgentSessionAdapter, delivery: Delivery, snapshot: PaneSnapshot | undefined, working: boolean): string | undefined {
  if (delivery.status !== 'confirmed' || !delivery.prompt) return;
  const entries = snapshot?.transcriptSupported ? snapshot.transcript?.entries : undefined;
  if (entries && !snapshot?.stale) {
    const at = promptIndex(entries, delivery.prompt);
    if (at >= 0) {
      for (const entry of entries.slice(at + 1)) {
        if (entry.role === 'user') break;
        if (entry.text.trim()) return working ? 'Reply arriving…' : 'Answered';
      }
    }
  }
  const feedback = readInputFeedback(delivery.data);
  if (feedback?.inputDelivery === 'in_composer' || feedback?.inputDelivery === 'agent_working') return;
  if (!adapter.transcriptReader) return 'Sent';
  return 'Sent · waiting for reply';
}
