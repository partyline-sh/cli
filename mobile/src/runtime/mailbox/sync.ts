import type { Batch, MailboxStore } from './store';
export interface MailboxTransport {
  list(after: number): Promise<Batch>;
  ack(position: number): Promise<void>;
}
export class MailboxSaveError extends Error {
  constructor(error: unknown) {
    const full = error instanceof Error && /SQLITE_FULL|database or disk is full/i.test(error.message);
    super(full ? 'Phone storage is full. Message delivery stopped before acknowledgement.'
      : 'Messages could not be saved. No acknowledgement was sent.');
  }
}
/** One sync per computer. A failed ack repeats from the durable position. */
export class MailboxSync {
  private running?: Promise<void>;
  private stopped = false;
  constructor(private machine: string, private store: MailboxStore, private transport: MailboxTransport) {}
  stop() { this.stopped = true; return this.running?.catch(() => {}); }
  run(): Promise<void> {
    if (this.stopped) return Promise.resolve();
    if (this.running) return this.running;
    this.running = this.drain().finally(() => { this.running = undefined; });
    return this.running;
  }
  private async drain() {
    while (!this.stopped) {
      const before = await this.store.position(this.machine);
      const batch = await this.transport.list(before);
      if (this.stopped) return;
      let saved: number;
      try { saved = await this.store.save(this.machine, batch); }
      catch (error) { throw new MailboxSaveError(error); }
      if (this.stopped) return;
      // Includes retrying an ack whose response was lost on the previous run.
      if (saved > batch.ack) await this.transport.ack(saved);
      if (saved >= batch.high) return;
      if (saved <= before) throw Error('Mailbox made no progress');
    }
  }
}
