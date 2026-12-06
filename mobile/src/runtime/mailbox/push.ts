import type { InnerMessage } from '../protocol/session';
import { pushDevice, type PushRegistration } from './push-device';
/** Serialized registration changes share one device registration across Macs using the same service. */
export class PushDelivery {
  private enabled = new Set<string>();
  private pending = new Map<string, { machine: string; message: InnerMessage }>();
  private queue: Promise<unknown> = Promise.resolve();
  private listener?: { remove(): void };
  private disposed = false;
  private token?: string;
  constructor(private send: (machine: string, message: InnerMessage) => void, private error: (machine: string) => void) {}
  private command(machine: string, type: string, data?: unknown) {
    for (const [id, p] of this.pending) if (p.machine === machine) this.pending.delete(id);
    const message = { type, id: crypto.randomUUID(), data };
    this.pending.set(message.id, { machine, message });
    try { this.send(machine, message); } catch { this.error(machine); }
  }
  retry() { for (const { machine, message } of this.pending.values()) { try { this.send(machine, message); } catch { this.error(machine); } } }
  private schedule(machine: string, operation: () => Promise<void>) {
    const job = this.queue.then(operation);
    this.queue = job.catch(() => { if (!this.disposed && machine) this.error(machine); });
    return this.queue;
  }
  async on(machine: string, ask = false, changedToken?: string) {
    this.enabled.add(machine);
    return this.schedule(machine, async () => {
      const token = changedToken ?? await pushDevice.token(ask);
      if (!token || !this.enabled.has(machine) || this.disposed) return;
      this.token = token;
      this.listener ??= pushDevice.listen(value => {
        // Consume the event token: Expo warns that querying it here can cause an infinite loop.
        for (const computer of this.enabled) void this.on(computer, false, value);
      });
      this.command(machine, 'push_info');
    });
  }
  result(machine: string, message: InnerMessage): boolean {
    if (message.type !== 'push_result' || !message.id) return false;
    const request = this.pending.get(message.id);
    if (!request || request.machine !== machine) return false;
    if (message.status !== 'ok') { this.error(machine); return true; }
    this.pending.delete(message.id);
    if (request.message.type !== 'push_info' || !this.enabled.has(machine)) return true;
    const address = (message.data as { address?: unknown } | undefined)?.address;
    if (address === '') return true;
    if (typeof address !== 'string') { this.error(machine); return true; }
    void this.schedule(machine, async () => {
      try { await this.register(machine, address); }
      catch {
        if (this.enabled.has(machine) && !this.disposed) this.command(machine, 'push_info');
        throw Error('Push unavailable');
      }
    });
    return true;
  }
  private async register(machine: string, address: string) {
    const url = new URL(address);
    if (url.protocol !== 'https:' || url.origin !== address) throw Error('Push unavailable');
    const token = this.token;
    if (!token || !this.enabled.has(machine) || this.disposed) return;
    const saved = await pushDevice.load();
    // Release registrations at a previous address, retaining other computers' registrations.
    for (const old of [...saved]) if (old.address !== address && old.machines.includes(machine)) await this.release(saved, old, machine);
    let registration = saved.find(r => r.address === address);
    if (registration && registration.token !== token) {
      await pushDevice.post(address, 'delete', { handle: registration.handle, secret: registration.secret });
      saved.splice(saved.indexOf(registration), 1);
      await pushDevice.save(saved);
      const machines = registration.machines;
      registration = await this.create(address, token, machines); saved.push(registration);
    }
    if (!registration) { registration = await this.create(address, token, []); saved.push(registration); }
    if (!registration.machines.includes(machine)) registration.machines.push(machine);
    await pushDevice.save(saved);
    // Off/unpair may have happened while the HTTP request was running. Its queued cleanup wins.
    if (!this.enabled.has(machine) || this.disposed) return;
    for (const computer of registration.machines) if (this.enabled.has(computer)) {
      this.command(computer, 'push_set', { handle: registration.handle, secret: registration.secret });
    }
  }
  private async create(address: string, token: string, machines: string[]): Promise<PushRegistration> {
    const body = await pushDevice.post(address, 'register', { provider: pushDevice.provider(), token });
    if (!/^[a-f0-9]{66}$/.test(body.handle) || !/^[a-f0-9]{64}$/.test(body.secret)) throw Error('Push unavailable');
    return { address, token, machines, handle: body.handle, secret: body.secret };
  }
  private async release(saved: PushRegistration[], registration: PushRegistration, machine: string) {
    const remaining = registration.machines.filter(m => m !== machine);
    if (!remaining.length) {
      await pushDevice.post(registration.address, 'delete', { handle: registration.handle, secret: registration.secret });
      saved.splice(saved.indexOf(registration), 1);
    } else registration.machines = remaining;
    await pushDevice.save(saved);
  }
  off(machine: string) {
    this.enabled.delete(machine);
    this.command(machine, 'push_set', { handle: '', secret: '' });
    return this.schedule(machine, async () => {
      const saved = await pushDevice.load();
      for (const registration of [...saved]) if (registration.machines.includes(machine)) await this.release(saved, registration, machine);
    });
  }
  prune(paired: string[]) {
    return this.schedule('', async () => {
      const saved = await pushDevice.load();
      for (const registration of [...saved]) for (const machine of [...registration.machines]) {
        if (!paired.includes(machine)) await this.release(saved, registration, machine);
      }
    });
  }
  disconnect(machine: string) {
    this.enabled.delete(machine);
    for (const [id, p] of this.pending) if (p.machine === machine) this.pending.delete(id);
  }
  idle() { return this.queue; }
  dispose() { this.disposed = true; this.listener?.remove(); this.pending.clear(); this.enabled.clear(); }
}
