import { mailboxWork } from './work';
import { PushDelivery } from './push';
import { importInbox } from './inbox';
import { inboxTransport } from './inbox-transport';
import type { ConversationPreferences } from './preferences';
import type { PairedComputer } from '../storage';
import type { InnerMessage } from '../protocol/session';
import type { ComputerHistory } from '../history-cache';
import { renderMailbox } from './render';
import { deviceMailbox, deliverySettings, tokenDigest } from './device';
import type { MailboxStore } from './store';
import { MailboxSaveError, MailboxSync } from './sync';
import type { SavedMessage } from './view';
export interface MailboxState { on: boolean; preferences?: ConversationPreferences; pending?: boolean; error?: string; syncedAt?: number; messages: SavedMessage[]; fallback?: ComputerHistory }
export class MailboxController {
  private computers = new Map<string, PairedComputer>();
  private states = new Map<string, MailboxState>();
  private syncs = new Map<string, MailboxSync>();
  private capabilities = new Set<string>();
  private requests = new Map<string, string>();
  private mutes = new Map<string, { machine: string; conversation: string; on: boolean; message: InnerMessage }>();
  private commands = new Map<string, InnerMessage>();
  private work = new Map<string, Promise<void>>();
  private removed = new Set<string>();
  private push = new PushDelivery((machine, message) => this.dispatch(machine, message), machine => this.update(machine, { error: 'Alerts could not be registered. Message delivery still catches up when opened.' }));
  private active = false;
  private timer?: ReturnType<typeof setInterval>;
  constructor(private publish: (machine: string, state: MailboxState) => void,
    private send: (machine: string, message: InnerMessage) => void,
    private history: (machine: string) => Promise<ComputerHistory>) {}
  private update(machine: string, patch: Partial<MailboxState>) {
    if (this.removed.has(machine)) return;
    const state = { on: false, messages: [], ...this.states.get(machine), ...patch };
    this.states.set(machine, state); this.publish(machine, state);
  }
  async start(computers: PairedComputer[]) {
    for (const c of computers) {
      this.computers.set(c.machine, c);
      try {
        const setting = await deliverySettings.load(c.machine, c.phone);
        if (!setting) continue; // Old phones never create a database or call the mailbox.
        this.update(c.machine, { on: setting.on });
        await this.refresh(c.machine);
      } catch { this.update(c.machine, { error: 'Saved delivery settings could not be loaded.' }); }
    }
    void this.push.prune(computers.map(c => c.machine));
    this.foreground(this.active);
  }
  foreground(active: boolean) {
    this.active = active;
    clearInterval(this.timer); this.timer = undefined;
    if (!active) return;
    for (const machine of this.computers.keys()) void this.refresh(machine);
    this.timer = setInterval(() => {
      this.push.retry();
      for (const [machine, message] of this.commands) if (this.capabilities.has(machine)) this.dispatch(machine, message);
      for (const request of this.mutes.values()) if (this.capabilities.has(request.machine)) this.dispatch(request.machine, request.message);
      for (const machine of this.computers.keys()) void this.refresh(machine);
    }, 15000);
  }
  async connected(computer: PairedComputer, capabilities: string[]) {
    const previous = this.computers.get(computer.machine);
    if (previous && previous.phone !== computer.phone) {
      await this.syncs.get(computer.machine)?.stop();
      await this.work.get(computer.machine);
      this.syncs.delete(computer.machine);
      this.requests.delete(computer.machine);
      await this.push.off(computer.machine); this.push.disconnect(computer.machine);
      this.update(computer.machine, { on: false, pending: false });
    }
    this.removed.delete(computer.machine);
    this.computers.set(computer.machine, computer);
    if (!capabilities.includes('mailbox')) { this.capabilities.delete(computer.machine); this.push.disconnect(computer.machine); return; }
    this.capabilities.add(computer.machine);
    try {
      const setting = await deliverySettings.load(computer.machine, computer.phone);
      if (setting) this.register(computer.machine, setting.on, setting.token);
      if (setting?.on) { await deliverySettings.save(computer.machine, true, computer.phone, computer.relay); void this.push.on(computer.machine); }
      else if (setting) void this.push.off(computer.machine);
      await this.refresh(computer.machine);
      for (const [conversation, pref] of Object.entries(this.states.get(computer.machine)?.preferences ?? {})) {
        if (pref.pending && pref.muted !== undefined) this.sendMute(computer.machine, conversation, pref.muted);
      }
    } catch { this.update(computer.machine, { error: 'Message delivery could not be registered. Reconnect to retry.' }); }
  }
  private dispatch(machine: string, message: InnerMessage) {
    if (!this.capabilities.has(machine) || this.removed.has(machine)) return;
    try { this.send(machine, message); }
    catch { this.update(machine, { error: 'Delivery settings are waiting for this computer to reconnect.' }); }
  }
  private register(machine: string, on: boolean, token: string) {
    const id = crypto.randomUUID(); this.requests.set(machine, id);
    this.update(machine, { pending: true });
    const message = { type: 'delivery_set', id, data: { on, digest: on ? tokenDigest(token) : '' } };
    this.commands.set(machine, message); this.dispatch(machine, message);
  }
  result(machine: string, message: InnerMessage) {
    if (this.push.result(machine, message)) return true;
    if (message.type !== 'delivery_result') return false;
    const mute = message.id && this.mutes.get(message.id);
    if (mute && mute.machine === machine) {
      if (message.status === 'ok') {
        this.mutes.delete(message.id!);
        void this.preference(machine, mute.conversation, pref => { if (pref.muted === mute.on) pref.pending = false; }).catch(() => this.update(machine, { error: 'Mute confirmation could not be saved. Reconnect to retry.' }));
      }
      return true;
    }
    if (!message.id || message.id !== this.requests.get(machine)) return false;
    if (message.status === 'ok') { this.requests.delete(machine); this.commands.delete(machine); }
    this.update(machine, { pending: message.status !== 'ok', error: message.status === 'ok' ? undefined : 'Computer refused message delivery. Reconnect to retry.' });
    return true;
  }
  async set(machine: string, on: boolean) {
    if (!this.capabilities.has(machine)) throw Error('Update and connect this computer to change message delivery');
    await this.work.get(machine);
    const setting = await deliverySettings.save(machine, on, this.computers.get(machine)?.phone, this.computers.get(machine)?.relay);
    this.update(machine, { on });
    this.register(machine, on, setting.token);
    if (!on) { await this.syncs.get(machine)?.stop(); this.syncs.delete(machine); }
    if (on) await this.push.on(machine, true); else await this.push.off(machine);
    await this.refresh(machine);
  }
  refresh(machine: string): Promise<void> {
    if (this.removed.has(machine)) return Promise.resolve();
    const running = this.work.get(machine);
    if (running) return running;
    const job = mailboxWork(machine, () => this.load(machine)).catch((error: unknown) => {
      this.update(machine, { error: error instanceof MailboxSaveError ? error.message : 'Messages could not be saved or synced. Check available storage and reconnect. Unconfirmed messages remain in the mailbox.' });
    }).finally(() => { this.work.delete(machine); });
    this.work.set(machine, job); return job;
  }
  private async load(machine: string) {
    const computer = this.computers.get(machine);
    const setting = computer && await deliverySettings.load(machine, computer.phone);
    if (!computer || this.removed.has(machine)) return;
    if (!setting && !(await deliverySettings.load(machine))) return;
    const store = await deviceMailbox();
    const scope = `${machine}:${computer.phone}`, before = await store.position(`${machine}:${computer.phone}`);
    let inboxError: MailboxSaveError | undefined;
    try { await importInbox(computer, store); } catch (error) { inboxError = new MailboxSaveError(error); }
    await this.render(computer, store);
    if (inboxError) throw inboxError;
    let syncError: unknown;
    if (setting?.on) {
      try {
        let sync = this.syncs.get(machine);
        if (!sync) { sync = new MailboxSync(`${machine}:${computer.phone}`, store, inboxTransport(computer, setting.token, store)); this.syncs.set(machine, sync); }
        await sync.run();
        this.update(machine, { syncedAt: Date.now(), error: undefined });
      } catch (error) { syncError = error; }
    }
    if (this.removed.has(machine)) return;
    if (await store.position(scope) !== before) await this.render(computer, store);
    if (syncError) throw syncError;
  }
  private async render(computer: PairedComputer, store: MailboxStore) {
    if (!this.removed.has(computer.machine)) this.update(computer.machine, await renderMailbox(computer, store, this.history));
  }
  private async preference(machine: string, conversation: string, change: (pref: import('./preferences').ConversationPreference) => void) {
    if (this.removed.has(machine) || !this.capabilities.has(machine) && !this.states.has(machine)) return;
    const store = await deviceMailbox();
    if (this.removed.has(machine)) return;
    const preferences = await store.preferences.change(machine, value => { const pref = value[conversation] ??= {}; change(pref); });
    this.update(machine, { preferences });
  }
  async read(machine: string, conversation: string, read: Record<string, number>) {
    await this.preference(machine, conversation, pref => {
      pref.read ??= {};
      for (const [id, rev] of Object.entries(read)) pref.read[id] = Math.max(pref.read[id] ?? -1, rev);
    });
  }
  private sendMute(machine: string, conversation: string, on: boolean) {
    for (const [id, prior] of this.mutes) if (prior.machine === machine && prior.conversation === conversation) this.mutes.delete(id);
    const id = crypto.randomUUID(), message = { type: 'delivery_mute', id, data: { conversation, on } };
    this.mutes.set(id, { machine, conversation, on, message }); this.dispatch(machine, message);
  }
  async mute(machine: string, conversation: string, on: boolean) {
    if (!this.capabilities.has(machine) && !this.states.has(machine)) throw Error('Update and connect this computer to mute alerts');
    if (!(await deliverySettings.load(machine))) {
      const setting = await deliverySettings.save(machine, false, this.computers.get(machine)?.phone);
      this.register(machine, false, setting.token);
    }
    await this.preference(machine, conversation, pref => { pref.muted = on; pref.pending = true; });
    this.sendMute(machine, conversation, on);
  }
  async forget(machine: string) {
    await this.push.off(machine);
    this.push.disconnect(machine);
    this.removed.add(machine);
    this.commands.delete(machine); this.requests.delete(machine);
    for (const [id, request] of this.mutes) if (request.machine === machine) this.mutes.delete(id);
    await this.syncs.get(machine)?.stop();
    await this.work.get(machine);
    await mailboxWork(machine, async () => {
      const setting = await deliverySettings.load(machine);
      if (setting) await (await deviceMailbox()).forget(machine);
      await deliverySettings.forget(machine);
    });
    this.syncs.delete(machine); this.states.delete(machine); this.computers.delete(machine); this.capabilities.delete(machine);
  }
  dispose() { this.push.dispose(); clearInterval(this.timer); for (const sync of this.syncs.values()) void sync.stop(); this.syncs.clear(); }
}
