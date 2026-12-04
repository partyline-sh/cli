import { requireNativeModule } from 'expo';
import { Platform } from 'react-native';
import type { PairedComputer } from '../storage';
import type { MailboxStore, Batch } from './store';
const native = () => requireNativeModule('MailboxFiles');
export const sharedSettings = {
  get: (machine: string): Promise<string | null> => Platform.OS === 'ios' ? native().deliveryGet(machine) : Promise.resolve(null),
  set: (machine: string, raw: string): Promise<void> => native().deliverySet(machine, raw),
  forget: (machine: string): Promise<void> => Platform.OS === 'ios' ? native().deliveryForget(machine) : Promise.resolve(),
  get enabled() { return Platform.OS === 'ios'; },
};
/** Each file stays in the shared inbox until SQLite has committed it and its position. */
export async function importInbox(computer: PairedComputer, store: MailboxStore) {
  if (Platform.OS !== 'ios') return;
  const scope = `${computer.machine}:${computer.phone}`;
  while (true) {
    const files: { name: string; body: string }[] = await native().inboxRead(computer.machine, computer.phone);
    for (const file of files) {
      const batch = JSON.parse(file.body) as Batch;
      await store.save(scope, batch);
    }
    const position = await store.position(scope);
    await native().inboxCommit(computer.machine, computer.phone, position, files.map(file => file.name));
    if (files.length < 10) return;
  }
}
