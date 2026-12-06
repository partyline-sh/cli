import { base64 } from '@scure/base';
import { open } from './envelope';
import { savedMessages } from './view';
import type { MailboxState } from './controller';
import type { MailboxStore } from './store';
import type { PairedComputer } from '../storage';
import type { ComputerHistory } from '../history-cache';
export async function renderMailbox(computer: PairedComputer, store: MailboxStore,
  history: (machine: string) => Promise<ComputerHistory>): Promise<Partial<MailboxState>> {
  const machine = computer.machine;
  let fallback: ComputerHistory | undefined, cacheFailed = false;
  try {
    // A damaged old cache cannot block authoritative mailbox receipts.
    if (!(await store.hasFallback(machine))) await store.importFallback(machine, await history(machine));
    fallback = await store.fallback(machine);
  } catch { cacheFailed = true; }
  try {
    await store.openSaved(`${machine}:${computer.phone}`, (seq, data) => open({ machine, route: computer.phone, sequence: BigInt(seq) },
      base64.decode(computer.private), base64.decode(computer.public), base64.decode(data)));
    return { messages: savedMessages(await store.messages(machine)), preferences: await store.preferences.load(machine), fallback,
      ...(cacheFailed ? { error: 'The earlier cache could not be imported. Mailbox messages are kept.' } : {}) };
  } catch { return { error: 'Messages are saved. Unlock this phone to open them.' }; }
}
