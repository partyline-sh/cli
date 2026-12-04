import { mailboxTransport } from './device';
import { importInbox } from './inbox';
import type { PairedComputer } from '../storage';
import type { MailboxStore } from './store';

export function inboxTransport(computer: PairedComputer, token: string, store: MailboxStore) {
  const transport = mailboxTransport(computer, token);
  return { ack: async (seq: number) => { await importInbox(computer, store); await transport.ack(seq); }, list: async (after: number) => {
    await importInbox(computer, store);
    const batch = await transport.list(Math.max(after, await store.position(`${computer.machine}:${computer.phone}`)));
    // The extension can ack while list is in flight. Import its receipts before saving the response.
    await importInbox(computer, store);
    return batch;
  } };
}
