import { afterEach, expect, it, vi } from 'vitest';
import { boundHistory, emptyHistory, historyBytes } from '../src/runtime/history-cache';
import * as cacheModule from '../src/runtime/history-cache';
import { PartylineClient } from '../src/runtime/client';
import type { Storage, PairedComputer } from '../src/runtime/storage';
import type { PhoneSession, InnerMessage } from '../src/runtime/protocol/session';
const id = '1'.repeat(32), now = Date.now();
const saved: PairedComputer = { machine: id, phone: '2'.repeat(32), token: '3'.repeat(64), private: '', public: '', relay: 'https://relay.test', name: 'Monolith', pairedAt: 1 };
const screen = (pane = '%1', ansi = 'saved output', at = now) => ({ session: { id: id + ':' + pane, computerId: id, pane, title: 'Project', engine: 'codex', state: 'idle', key: 'run-1' }, terminal: { ansi, columns: 80, rows: 24, receivedAt: at } });
const history = () => boundHistory({ version: 1, screens: [screen()], chat: { receivedAt: now, messages: [{ id: 'old', computerId: id, name: 'claude', text: 'saved message', at: new Date(now).toISOString(), own: false }] } }, id);
class Session {
    static all: Session[] = [];
    sent: InnerMessage[] = [];
    constructor(_: unknown, public receive: (m: InnerMessage) => void, public closed: (s: string) => void) { Session.all.push(this); }
    connect() { }
    subscribe() { }
    unsubscribe() { }
    send(m: InnerMessage[]) { this.sent.push(...m); }
    close() { }
}
const clients: PartylineClient[] = [];
function fixture() { let value = history(); const storage: Storage = { loadComputers: async () => [saved], saveComputer: async () => { }, forgetComputer: async () => { value = emptyHistory(); }, loadState: async () => ({}), saveState: async () => { }, loadHistory: async () => value, saveHistory: vi.fn(async (_, v) => { value = structuredClone(v); }) }; const client = new PartylineClient(storage, Session as unknown as typeof PhoneSession, async () => saved); clients.push(client); return { client, storage, cache: () => value }; }
const connect = (s: Session) => s.receive({ type: 'hello', data: { capabilities: ['sessions', 'out', 'chat', 'input', 'chat_send', 'session_manager'], hostname: 'Monolith' } });
const inventory = (s: Session, key = 'run-1') => s.receive({ type: 'sessions', data: [{ pane: '%1', key, title: 'Project', engine: 'codex', width: '80', height: '24', state: 'idle' }] });
afterEach(() => { clients.splice(0).forEach(c => c.dispose()); vi.useRealTimers(); Session.all = []; });
it('restores before connecting, then replaces the screen and chat completely', async () => {
    const { client } = fixture();
    await client.start();
    expect(client.snapshot().panes[id + ':%1']).toMatchObject({ cached: true, stale: true, terminal: { ansi: 'saved output' } });
    expect(client.snapshot().sessions[0].cached).toBe(true);
    expect(client.snapshot().chatSync?.[id]).toMatchObject({ stale: true, cached: true });
    const s = Session.all[0];
    connect(s);
    inventory(s);
    expect(client.snapshot().panes[id + ':%1'].cached).toBe(true);
    s.receive({ type: 'out', pane: '%1', data: 'new screen' });
    expect(client.snapshot().panes[id + ':%1']).toMatchObject({ cached: false, stale: false, terminal: { ansi: 'new screen' } });
    s.receive({ type: 'chat', data: { messages: [] } });
    expect(client.snapshot().chat).toEqual([]);
    expect(client.snapshot().chatSync?.[id]).toMatchObject({ stale: false });
});
it('keeps drafts and refuses cached input until inventory and a fresh frame arrive', async () => {
    const { client } = fixture();
    await client.start();
    const s = Session.all[0];
    connect(s);
    client.actions.setDraft(id, '%1', 'my draft');
    const refused = await client.actions.sendText(id, '%1', 'my draft');
    expect(refused.status).toBe('not-sent');
    expect(client.snapshot().drafts[id + ':%1']).toBe('my draft');
    expect(s.sent.some(m => m.type === 'input')).toBe(false);
    inventory(s);
    s.receive({ type: 'out', pane: '%1', data: 'fresh' });
    await client.actions.sendText(id, '%1', 'my draft');
    expect(s.sent.some(m => m.type === 'input')).toBe(true);
});
it('drops a replaced target and removes closed sessions from disk', async () => {
    const { client, cache } = fixture();
    await client.start();
    const s = Session.all[0];
    connect(s);
    inventory(s, 'replacement');
    expect(client.snapshot().panes[id + ':%1']?.terminal).toBeUndefined();
    expect(cache().screens).toEqual([]);
    s.receive({ type: 'out', pane: '%1', data: 'replacement output' });
    s.receive({ type: 'sessions', data: [] });
    expect(cache().screens).toEqual([]);
    expect(client.snapshot().panes[id + ':%1']).toBeUndefined();
});
it('coalesces writes and never resurrects a forgotten cache from a timer', async () => {
    vi.useFakeTimers();
    const { client, storage, cache } = fixture();
    await client.start();
    const s = Session.all[0];
    connect(s);
    inventory(s);
    for (let i = 0; i < 10; i++)
        s.receive({ type: 'out', pane: '%1', data: 'frame ' + i });
    expect(storage.saveHistory).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1000);
    expect(storage.saveHistory).toHaveBeenCalledTimes(1);
    expect(cache().screens[0].terminal!.ansi).toBe('frame 9');
    s.receive({ type: 'out', pane: '%1', data: 'unsaved' });
    await client.actions.forgetComputer(id);
    await vi.advanceTimersByTimeAsync(2000);
    expect(cache().screens).toEqual([]);
    expect(storage.saveHistory).toHaveBeenCalledTimes(1);
});
it('continues connecting when saved cache is corrupt', async () => { const { client, storage } = fixture(); storage.loadHistory = async () => { throw Error('corrupt ciphertext'); }; await client.start(); expect(Session.all).toHaveLength(1); expect(client.snapshot().loading).toBe(false); expect(client.snapshot().storageWarning).toContain('recent history'); });
it('caps storage, rejects foreign entries and never truncates ANSI', () => {
    const many = Array.from({ length: 30 }, (_, i) => screen('%' + i, 'x'.repeat(100000), now - i));
    const bounded = boundHistory({ version: 1, screens: [screen('%90', 'x'.repeat(200000)), ...many, { ...screen('%99'), session: { ...screen().session, computerId: 'another' } }] }, id);
    expect(new TextEncoder().encode(JSON.stringify(bounded)).length).toBeLessThanOrEqual(historyBytes);
    expect(bounded.screens.length).toBeLessThanOrEqual(12);
    expect(bounded.screens.some(s => ['%90', '%99'].includes(s.session.pane))).toBe(false);
    expect(bounded.screens[0].session.pane).toBe('%0');
    expect(bounded.screens.every(s => s.terminal!.ansi.length === 100000)).toBe(true);
});
it('keeps only one cache write in flight and writes the latest state after a slow write', async () => {
    vi.useFakeTimers();
    const { client, storage } = fixture();
    let release!: () => void;
    vi.mocked(storage.saveHistory!).mockImplementationOnce(() => new Promise<void>(resolve => { release = resolve; }));
    await client.start();
    const s = Session.all[0];
    connect(s);
    inventory(s);
    s.receive({ type: 'out', pane: '%1', data: 'first' });
    await vi.advanceTimersByTimeAsync(1000);
    for (let i = 0; i < 3; i++) {
        s.receive({ type: 'out', pane: '%1', data: 'latest ' + i });
        await vi.advanceTimersByTimeAsync(1000);
    }
    expect(storage.saveHistory).toHaveBeenCalledTimes(1);
    release();
    await vi.advanceTimersByTimeAsync(0);
    expect(storage.saveHistory).toHaveBeenCalledTimes(2);
    expect(vi.mocked(storage.saveHistory!).mock.calls[1][1].screens[0].terminal!.ansi).toBe('latest 2');
});
it('keeps in-memory terminal ownership across a transient reconnect', async () => {
    const { client } = fixture(); await client.start();
    const first = Session.all[0]; connect(first); inventory(first);
    first.receive({ type: 'out', pane: '%1', data: 'before disconnect' });
    client.foreground(false);
    expect(client.snapshot().sessions[0].cached).toBeFalsy();
    expect(client.snapshot().panes[id + ':%1']).toMatchObject({ cached: false, stale: true });
    client.foreground(true);
    const second = Session.all[1]; connect(second); inventory(second);
    second.receive({ type: 'out', pane: '%1', data: 'current' });
    expect(client.snapshot().panes[id + ':%1']).toMatchObject({ cached: false, terminal: { ansi: 'current' } });
});
it('waits for current room content before sending from a saved chat', async () => {
    const { client } = fixture();
    await client.start();
    const s = Session.all[0];
    connect(s);
    expect((await client.actions.sendChat(id, 'hello')).status).toBe('not-sent');
    expect(s.sent.some(m => m.type === 'chat_send')).toBe(false);
    s.receive({ type: 'chat', data: { messages: [] } });
    await client.actions.sendChat(id, 'hello');
    expect(s.sent.some(m => m.type === 'chat_send')).toBe(true);
});
it('starts caching again when the same computer is paired after being forgotten', async () => {
    vi.useFakeTimers();
    const { client, storage } = fixture();
    await client.start();
    await client.actions.forgetComputer(id);
    await client.actions.pair('test pairing transport');
    const current = Session.all.at(-1)!;
    connect(current);
    inventory(current);
    current.receive({ type: 'out', pane: '%1', data: 'new pairing content' });
    await vi.advanceTimersByTimeAsync(1000);
    expect(storage.saveHistory).toHaveBeenCalled();
    expect(vi.mocked(storage.saveHistory!).mock.calls.at(-1)![1].screens[0].terminal!.ansi).toBe('new pairing content');
});

it('releases a restored shell after fresh inventory and output even if detection stays unavailable', async () => {
    const { client, storage } = fixture();
    const savedHistory = history(); savedHistory.screens[0].session.engine = '';
    storage.loadHistory = async () => savedHistory;
    await client.start(); const s = Session.all[0]; connect(s);
    const update = () => s.receive({ type: 'sessions', data: [{ pane: '%1', engine: '', key: 'run-1', title: 'Shell', detectionUnavailable: true }] });
    update();
    expect(client.snapshot().panes[id + ':%1'].cached).toBe(true);
    const resyncs = s.sent.filter(m => m.type === 'resync').length;
    update(); expect(s.sent.filter(m => m.type === 'resync')).toHaveLength(resyncs);
    s.receive({ type: 'out', pane: '%1', data: 'fresh shell prompt' });
    expect(client.snapshot().panes[id + ':%1']).toMatchObject({ cached: false, terminal: { ansi: 'fresh shell prompt' } });
    expect((await client.actions.sendKey(id, '%1', 'Tab')).status).toBe('waiting');
});

it('does no history bounding while frames arrive and bounds once in the throttled writer', async () => {
    vi.useFakeTimers(); const spy = vi.spyOn(cacheModule, 'boundHistory');
    try {
        const { client } = fixture(); await client.start(); const s = Session.all[0]; connect(s); inventory(s);
        spy.mockClear();
        for (let i = 0; i < 100; i++) s.receive({ type: 'out', pane: '%1', data: 'frame ' + i });
        expect(spy).not.toHaveBeenCalled();
        await vi.advanceTimersByTimeAsync(1000); expect(spy).toHaveBeenCalledTimes(1);
    } finally { spy.mockRestore(); }
});

it('prunes a previously live pane when the fresh inventory says it is closed', async () => {
    const { client, cache } = fixture(); await client.start(); const s = Session.all[0]; connect(s); inventory(s);
    s.receive({ type: 'out', pane: '%1', data: 'live screen' });
    s.receive({ type: 'sessions', data: [] });
    expect(client.snapshot().panes[id + ':%1']).toBeUndefined(); expect(cache().screens).toEqual([]);
});

it('permits confirmed closing after fresh inventory without waiting for the cached screen', async () => {
  const { client } = fixture(); await client.start(); const s = Session.all[0]; connect(s);
  expect((await client.actions.closeSavedSession!(id, '%1', 'run-1')).status).toBe('not-sent');
  inventory(s);
  expect(client.snapshot().panes[id + ':%1'].cached).toBe(true);
  expect((await client.actions.closeSavedSession!(id, '%1', 'run-1')).status).toBe('waiting');
  expect(s.sent.some(m => m.type === 'session_close')).toBe(true);
  expect((await client.actions.sendKey(id, '%1', 'Tab')).status).toBe('not-sent');
});

it('reopens saved turns before connecting and merges a rolling window with a growing reply', async () => {
    vi.useFakeTimers();
    const { client, storage, cache } = fixture();
    await client.start();
    const wire = Session.all[0];
    connect(wire); inventory(wire);
    const reply = (text: string) => ({ role: 'assistant', text, tools: [] });
    wire.receive({ type: 'transcript:%1', revision: 3, data: [reply('First'), reply('Second'), reply('Writ')] });
    await vi.advanceTimersByTimeAsync(1000);
    const savedTurns = cache().screens[0].transcript!;
    expect(savedTurns.revision).toBe(3);
    const reopened = new PartylineClient(storage, Session as unknown as typeof PhoneSession, async () => saved);
    clients.push(reopened);
    await reopened.start();
    const pane = () => reopened.snapshot().panes[id + ':%1'];
    expect(pane().transcript?.entries).toEqual(savedTurns.entries);
    const next = Session.all.at(-1)!;
    connect(next); inventory(next);
    next.receive({ type: 'transcript:%1', revision: 4, data: [reply('Second'), reply('Writing'), reply('Done')] });
    const rows = pane().transcript!.entries;
    expect(rows.map(r => r.text)).toEqual(['First','Second','Writing','Done']);
    expect(rows.slice(0,3).map(r => r.id)).toEqual(savedTurns.entries.map(r => r.id));
    next.receive({ type: 'transcript:%1', revision: 4, data: [reply('Second'), reply('Writing'), reply('Done')] });
    expect(pane().transcript!.entries).toEqual(rows);
});

it('preserves the last good snapshot across empty refreshes, an offline restart and reconnection', async () => {
    vi.useFakeTimers();
    const { client, storage, cache } = fixture();
    await client.start();
    const wire = Session.all[0];
    connect(wire); inventory(wire);
    const first = { role: 'user', text: 'Keep this turn', tools: [] };
    const reply = { role: 'assistant', text: 'New reply', tools: [] };
    const topic = 'transcript:%1';
    wire.receive({ type: topic, revision: 1, data: [first] });
    const good = client.snapshot().panes[id + ':%1'].transcript!;
    for (const data of [[], null]) {
        wire.receive({ type: topic, revision: 2, data });
        await vi.advanceTimersByTimeAsync(1000);
        expect(client.snapshot().panes[id + ':%1'].transcript).toBe(good);
        expect(cache().screens[0].transcript).toEqual(good);
    }
    const reopened = new PartylineClient(storage, Session as unknown as typeof PhoneSession, async () => saved);
    clients.push(reopened);
    await reopened.start();
    const pane = () => reopened.snapshot().panes[id + ':%1'];
    expect(pane().transcript).toEqual(good);
    const next = Session.all.at(-1)!;
    connect(next); inventory(next);
    next.receive({ type: topic, revision: 1, data: [] });
    for (let i = 0; i < 2; i++) next.receive({ type: topic, revision: 2, data: [first, reply] });
    expect(pane().transcript!.entries.map(row => row.text)).toEqual([first.text, reply.text]);
    expect(pane().transcript!.entries[0].id).toBe(good.entries[0].id);
    inventory(next, 'another-session');
    next.receive({ type: topic, revision: 1, data: [] });
    expect(pane().transcript!.entries).toEqual([]);
});

it('bounds cached conversations even when a transcript arrives before a terminal frame', () => {
    const source = { session: screen().session, transcript: { revision: 12, receivedAt: now,
        entries: Array.from({ length: 215 }, (_, i) => ({ id: String(i), role: 'assistant', text: 'reply', tools: [] })) } };
    const result = boundHistory({ version: 1, screens: [source] }, id);
    expect(result.screens[0].transcript!.entries).toHaveLength(200);
    expect(result.screens[0].transcript!.entries[0].id).toBe('15');
    expect(result.screens[0].terminal).toBeUndefined();
});

it('clears turns on a disjoint live snapshot and discards them when tmux reuses the pane', async () => {
    const { client } = fixture();
    await client.start();
    const wire = Session.all[0];
    connect(wire); inventory(wire);
    const send = (text: string) => wire.receive({ type: 'transcript:%1', data: [{ role: 'user', text, tools: [] }] });
    send('Ended conversation'); send('New conversation');
    const pane = () => client.snapshot().panes[id + ':%1'];
    expect(pane().transcript!.entries.map(r => r.text)).toEqual(['New conversation']);
    inventory(wire, 'replacement');
    expect(pane().transcript).toBeUndefined();
});

it('resumes from disk, patches by index, fills a gap, and pages older turns only on request', async () => {
    vi.useFakeTimers();
    const { client, storage, cache } = fixture();
    const hello = {type: 'hello', data: {capabilities: ['transcript', 'transcript_index']}};
    const topic = 'transcript:%1';
    const row = (index: number, text = 'same') => ({index, role: 'assistant', text, tools: []});
    const frame = (mode: string, version: number, total: number, entries: ReturnType<typeof row>[], baseVersion?: number) =>
        ({conversation: 'file', epoch: 'run', mode, version, total, entries, baseVersion});
    await client.start();
    const wire = Session.all[0];
    wire.receive(hello); inventory(wire);
    client.actions.selectSession({computerId: id, pane: '%1'});
    wire.receive({type: topic, data: frame('tail', 1, 6, [row(3), row(4), row(5)])});
    await vi.advanceTimersByTimeAsync(1000);
    expect(cache().screens[0].transcript).toMatchObject({conversation: 'file', epoch: 'run', revision: 1, total: 6});
    const reopened = new PartylineClient(storage, Session as unknown as typeof PhoneSession, async () => saved);
    clients.push(reopened); await reopened.start();
    const history = () => reopened.snapshot().panes[id + ':%1'].transcript!;
    expect(history().entries.map(r => r.index)).toEqual([3,4,5]);
    const next = Session.all.at(-1)!;
    next.receive(hello); inventory(next);
    reopened.actions.selectSession({computerId: id, pane: '%1'});
    expect(next.sent.filter(m => m.type === 'transcript_cursor').at(-1)?.data).toEqual({conversation: 'file', epoch: 'run', version: 1});
    const last = history().entries[2];
    next.receive({type: topic, data: frame('delta', 2, 7, [row(4, 'edited'), row(6, 'new')], 1)});
    expect(history().entries.map(r => r.text)).toEqual(['same','edited','same','new']);
    expect(history().entries[2]).toBe(last);
    const unchanged = history().entries;
    next.receive({type: topic, data: frame('delta', 2, 7, [], 2)});
    expect(history().entries).toBe(unchanged);
    expect(next.sent.some(m => m.type === 'transcript_page')).toBe(false);
    next.receive({type: topic, data: frame('tail', 4, 10, [row(9)])});
    const pages = () => next.sent.filter(m => m.type === 'transcript_page');
    expect(pages().at(-1)?.data).toEqual({conversation:'file',before:9});
    next.receive({type:'input_result',id:pages().at(-1)!.id,status:'ok',data:frame('page',4,10,[row(6,'stale overlap'),row(7),row(8)])});
    expect(history().entries.map(r => r.index)).toEqual([3,4,5,6,7,8,9]);
    expect(history().entries.find(r => r.index === 6)?.text).toBe('new');
    reopened.actions.loadOlder!(id,'%1'); reopened.actions.loadOlder!(id,'%1');
    expect(pages()).toHaveLength(2);
    expect(pages().at(-1)?.data).toEqual({conversation:'file',before:3});
    next.receive({type:'input_result',id:pages().at(-1)!.id,status:'ok',data:frame('page',4,10,[row(0),row(1),row(2)])});
    expect(history().entries.map(r => r.index)).toEqual([0,1,2,3,4,5,6,7,8,9]);
    next.receive({type: topic, data: frame('delta', 8, 10, [row(1, 'wrong base')], 7)});
    expect(history().revision).toBe(4);
    expect(next.sent.filter(m => m.type === 'transcript_cursor').at(-1)?.data).toEqual({});
    next.receive({type:topic,data:{...frame('tail',1,1,[row(0,'different chat')]),conversation:'replacement'}});
    expect(history().entries.map(r=>r.text)).toEqual(['different chat']);
});

it('recovers after foregrounding when transcript data arrives before cached pane identity is verified', async () => {
    vi.useFakeTimers();
    const { client } = fixture();
    await client.start();
    client.actions.selectSession({ computerId: id, pane: '%1' });
    client.foreground(false);
    client.foreground(true);
    const wire = Session.all.at(-1)!;
    wire.receive({ type: 'hello', data: { capabilities: ['transcript', 'transcript_index'] } });
    const sendTail = (text: string) => wire.receive({ type: 'transcript:%1', data: {
        mode: 'tail', conversation: 'long-session', epoch: 'new-host', version: 1, total: 5000,
        entries: [{ index: 4999, role: 'assistant', text }],
    } });
    sendTail('Unverified frame');
    expect(client.snapshot().panes[id + ':%1'].transcript).toBeUndefined();
    await vi.advanceTimersByTimeAsync(12000);
    expect(wire.sent).toContainEqual({ type: 'resync', pane: 'sessions' });
    inventory(wire);
    expect(wire.sent).toContainEqual({ type: 'resync', pane: 'transcript:%1' });
    sendTail('Latest reply');
    wire.receive({ type: 'out', pane: '%1', data: 'idle' });
    expect(client.snapshot().panes[id + ':%1']).toMatchObject({
        stale: false, transcriptRefreshing: false, transcript: { total: 5000, entries: [{ text: 'Latest reply' }] },
    });
});
