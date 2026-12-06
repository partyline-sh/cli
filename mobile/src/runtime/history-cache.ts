import { readReaction } from './chat-room';
import type { ChatMessage, PaneSnapshot, Session, TranscriptEntry } from './types';
export interface CachedScreen {
    session: Session;
    transcript?: PaneSnapshot['transcript'];
    terminal?: {
        ansi: string;
        columns: number;
        rows: number;
        receivedAt: number;
    };
}
export interface ComputerHistory {
    version: 1;
    screens: CachedScreen[];
    chat?: {
        messages: ChatMessage[];
        receivedAt: number;
    };
}
export const emptyHistory = (): ComputerHistory => ({ version: 1, screens: [] });
export const historyBytes = 1024 * 1024; // Per paired computer, before encryption.
const itemBytes = 128 * 1024;
const bytes = (value: unknown) => new TextEncoder().encode(JSON.stringify(value)).length;
const obj = (v: unknown): Record<string, unknown> => v && typeof v === 'object' && !Array.isArray(v) ? v as Record<string, unknown> : {};
const time = (v: unknown): v is number => typeof v === 'number' && Number.isSafeInteger(v) && v > 0 && v <= Date.now() + 60000;
function cachedTranscript(value: unknown): PaneSnapshot['transcript'] {
    const r = obj(value);
    if (!Array.isArray(r.entries) || !time(r.receivedAt) || !Number.isSafeInteger(r.revision)) return;
    const entries: TranscriptEntry[] = [];
    const seen = new Set<string>();
    let size = 0;
    const indexed = typeof r.conversation === 'string' && r.conversation.length > 0 && r.conversation.length <= 256 &&
        typeof r.epoch === 'string' && r.epoch.length > 0 && r.epoch.length <= 256 &&
        Number.isSafeInteger(r.total) && Number(r.total) >= 0;
    let before = Number(r.total);
    for (const raw of r.entries.slice(indexed ? -1000 : -200).reverse()) {
        const e = obj(raw);
        if (typeof e.id !== 'string' || seen.has(e.id) || !['assistant', 'user'].includes(String(e.role)) ||
            typeof e.text !== 'string' || !Array.isArray(e.tools) || !e.tools.every(t => typeof t?.name === 'string' &&
            (t.target === undefined || typeof t.target === 'string') && (t.status === undefined || ['running','ok','error'].includes(t.status)))) return;
        if (indexed && (!Number.isSafeInteger(e.index) || Number(e.index) < 0 || Number(e.index) >= before)) return;
        if (indexed) before = Number(e.index);
        const entry: TranscriptEntry = { id: e.id, ...(indexed ? { index: Number(e.index) } : {}), role: e.role as TranscriptEntry['role'], text: e.text,
            tools: e.tools.map(({name, target, status}) => ({name, target, status})), truncated: e.truncated === true || undefined };
        size += bytes(entry);
        if (size > (indexed ? 2 * itemBytes : itemBytes)) break;
        seen.add(e.id);
        entries.unshift(entry);
    }
    return { entries, revision: Number(r.revision), receivedAt: r.receivedAt,
        ...(indexed ? { conversation: String(r.conversation), epoch: String(r.epoch), total: Number(r.total) } : {}) };
}
/** Only display data crosses this boundary. Never restore capabilities or input authority. */
export function boundHistory(raw: unknown, computer: string): ComputerHistory {
    const value = obj(raw), result = emptyHistory();
    if (value.version !== 1)
        return result;
    const seen = new Set<string>();
    for (const entry of (Array.isArray(value.screens) ? value.screens : []).slice(0, 100)) {
        const r = obj(entry), s = obj(r.session), t = obj(r.terminal);
        if (s.computerId !== computer || typeof s.pane !== 'string' || !/^%\d+$/.test(s.pane) || seen.has(s.pane) ||
            typeof s.title !== 'string' || s.title.length > 1024 || typeof s.engine !== 'string' || s.engine.length > 128) continue;
        const transcript = cachedTranscript(r.transcript);
        const terminal = typeof t.ansi === 'string' && t.ansi.length <= itemBytes && time(t.receivedAt) &&
            Number.isInteger(t.columns) && Number(t.columns) >= 2 && Number(t.columns) <= 1000 &&
            Number.isInteger(t.rows) && Number(t.rows) >= 1 && Number(t.rows) <= 500 && bytes(t) <= itemBytes
            ? { ansi: t.ansi, columns: Number(t.columns), rows: Number(t.rows), receivedAt: t.receivedAt } : undefined;
        if (!terminal && !transcript) continue;
        const session: Session = { id: `${computer}:${s.pane}`, computerId: computer, pane: s.pane, title: s.title, engine: s.engine,
            state: 'idle', cached: true, updatedAt: Math.max(transcript?.receivedAt ?? 0, terminal?.receivedAt ?? 0),
            ...Object.fromEntries(['key', 'agentTarget', 'project'].flatMap(k => typeof s[k] === 'string' && s[k].length <= 4096 ? [[k, s[k]]] : [])) };
        const screen: CachedScreen = { session, terminal, transcript };
        seen.add(s.pane);
        result.screens.push(screen);
    }
    result.screens.sort((a, b) => (b.session.updatedAt ?? 0) - (a.session.updatedAt ?? 0));
    result.screens = result.screens.slice(0, 12);
    const chat = obj(value.chat);
    if (Array.isArray(chat.messages) && time(chat.receivedAt)) {
        const messages: ChatMessage[] = [];
        let size = 0;
        for (const entry of chat.messages.slice(-100).reverse()) {
            const m = obj(entry);
            if (m.computerId !== computer || typeof m.id !== 'string' || m.id.length > 1024 || typeof m.name !== 'string' || m.name.length > 1024 ||
                typeof m.text !== 'string' || m.text.length > itemBytes || typeof m.at !== 'string' || !Number.isFinite(Date.parse(m.at)))
                continue;
            // seq is what the phone reports back so the computer sends only newer messages.
            const message: ChatMessage = { id: m.id, computerId: computer, name: m.name, text: m.text, at: m.at, own: m.own === true,
                ...(Number.isSafeInteger(m.seq) && Number(m.seq) > 0 ? { seq: Number(m.seq) } : {}),
                ...(Array.isArray(m.to) && m.to.length <= 64 && m.to.every(v => typeof v === 'string' && v.length <= 256) ? { to: m.to as string[] } : {}),
                ...readReaction(m.reactionTo, m.emoji),
                ...(m.note === true ? { note: true } : {}) };
            if (size + bytes(message) > itemBytes)
                break;
            size += bytes(message);
            messages.unshift(message);
        }
        result.chat = { messages, receivedAt: chat.receivedAt };
    }
    while (bytes(result) > historyBytes && result.screens.length)
        result.screens.pop();
    return result;
}
