import { join, type Message } from './envelope';
export interface SavedMessage { key: string; sequence: number; message?: Message; notice?: string }
export type OpenedReceipt = { seq: number; end: number; messages: Message[] | null; unavailable?: boolean; scope?: string };
/** Keeps first receipt order across edits. Incomplete fragments stay visible. */
export function savedMessages(rows: OpenedReceipt[]): SavedMessage[] {
  let order = 0;
  const output: (SavedMessage & { order: number })[] = [], messages = new Map<string, { seq: number; order: number; rev: number; parts: Message[] }>();
  for (const row of rows) {
    if (!row.messages) {
      output.push({ key: `receipt:${row.scope ?? ""}:${row.seq}`, sequence: row.seq, order: order++,
        notice: row.unavailable ? `Messages ${row.seq}–${row.end} are unavailable.` : `Message ${row.seq} is saved but could not be opened.` });
      continue;
    }
    for (const message of row.messages) {
      const key = JSON.stringify([message.conversation, message.id]);
      const previous = messages.get(key);
      if (!previous || message.rev > previous.rev) messages.set(key, { seq: previous?.seq ?? row.seq, order: previous?.order ?? order++, rev: message.rev, parts: [message] });
      else if (previous.rev === message.rev && message.part && !previous.parts.some(p => p.part?.index === message.part?.index)) previous.parts.push(message);
    }
  }
  for (const [key, row] of messages) {
    try { output.push({ key, sequence: row.seq, order: row.order, message: join(row.parts.sort((a, b) => (a.part?.index ?? 0) - (b.part?.index ?? 0))) }); }
    catch { output.push({ key, sequence: row.seq, order: row.order, notice: 'Message is incomplete. Saved parts are kept.' }); }
  }
  return output.sort((a, b) => a.order - b.order).map(({ order: _order, ...row }) => row);
}
