import type { PartylineState, Session } from '../types';
import type { SavedMessage } from './view';
export const sessionConversation = (session: Session) => session.key && !session.key.startsWith('new-') && !session.detected && ['claude', 'codex'].includes(session.engine) ? `${session.engine}:${session.key}` : undefined;
export function hasSavedConversations(app: PartylineState, machine: string) {
  const computer = app.computers.find(item => item.id === machine);
  return !!computer && (computer.capabilities?.includes('mailbox') || computer.connection !== 'connected' && !!app.mailboxes?.[machine]);
}
/** Room envelopes omit sender identity; only authenticated live/cache rows can supply it. */
export function roomMetadata(app: PartylineState, machine: string, id: string) {
  return app.chat?.find(item => item.computerId === machine && String(item.seq) === id)
    ?? app.mailboxes?.[machine]?.fallback?.chat?.messages.find(item => String(item.seq) === id);
}
export function conversationRows(app: PartylineState, machine: string, conversation: string): SavedMessage[] {
  // Unopened envelopes have no conversation metadata. Show their gaps without guessing a thread.
  const saved = (app.mailboxes?.[machine]?.messages ?? []).filter(row => !row.message || row.message.conversation === conversation);
  if (conversation !== 'chat') return saved;
  const ids = new Set(saved.flatMap(row => row.message ? [row.message.id] : []));
  const live: SavedMessage[] = app.chat.filter(m => m.computerId === machine && m.seq !== undefined && !ids.has(String(m.seq))).map(m => ({
    key: JSON.stringify(['chat', String(m.seq)]), sequence: 0,
    message: { v: 1, conversation: 'chat', id: String(m.seq), rev: 0, at: m.at, kind: m.own ? 'user' : 'chat', text: m.text },
  }));
  const rows = [...saved];
  for (const row of live.sort((a, b) => Number(a.message!.id) - Number(b.message!.id))) {
    const before = rows.findIndex(item => item.message && /^\d+$/.test(item.message.id) && Number(item.message.id) > Number(row.message!.id));
    if (before < 0) rows.push(row); else rows.splice(before, 0, row);
  }
  return rows;
}
export function conversations(app: PartylineState) {
  return app.computers.filter(computer => hasSavedConversations(app, computer.id)).flatMap(computer => {
    const groups = new Map<string, { title: string; at: number; unread: number }>();
    const state = app.mailboxes?.[computer.id];
    for (const row of state?.messages ?? []) {
      const m = row.message;
      if (!m) continue;
      const previous = groups.get(m.conversation) ?? { title: m.conversation === 'chat' ? 'Chat' : m.conversation, at: 0, unread: 0 };
      const at = Date.parse(m.at) || 0;
      if (at >= previous.at) { previous.at = at; previous.title = m.title ?? previous.title; }
      if (m.kind !== 'user' && !(m.conversation === 'chat' && roomMetadata(app, computer.id, m.id)?.own) && (state?.preferences?.[m.conversation]?.read?.[m.id] ?? -1) < m.rev) previous.unread++;
      groups.set(m.conversation, previous);
    }
    for (const session of [...app.sessions.filter(s => s.computerId === computer.id), ...(state?.fallback?.screens.map(s => s.session) ?? [])]) {
      const id = sessionConversation(session);
      if (!id || !['claude', 'codex'].includes(session.engine)) continue;
      const prior = groups.get(id);
      groups.set(id, { title: session.title, at: Math.max(prior?.at ?? 0, session.updatedAt ?? 0), unread: prior?.unread ?? 0 });
    }
    if (state?.fallback?.chat && !groups.has('chat')) groups.set('chat', { title: 'Chat', at: state.fallback.chat.receivedAt, unread: 0 });
    return [...groups].map(([id, value]) => ({ machine: computer.id, computer: computer.name, id, ...value }));
  }).sort((a, b) => b.at - a.at || a.machine.localeCompare(b.machine) || a.id.localeCompare(b.id));
}
