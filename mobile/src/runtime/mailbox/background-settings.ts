import * as SecureStore from 'expo-secure-store';
import { Platform } from 'react-native';
const key = 'partyline.mailbox.background.v1';
const options = { keychainAccessible: SecureStore.AFTER_FIRST_UNLOCK_THIS_DEVICE_ONLY, requireAuthentication: false };
let writes: Promise<unknown> = Promise.resolve();
// An index of machine IDs only. Tokens and routing remain in the existing mailbox settings.
// Stale IDs are harmless: a missing or disabled setting never fetches or creates a database.
export const backgroundMachines = {
  async load(): Promise<string[]> {
    if (Platform.OS !== 'android') return [];
    const ids: unknown = JSON.parse(await SecureStore.getItemAsync(key, options) ?? '[]');
    if (!Array.isArray(ids) || ids.some(id => typeof id !== 'string' || !/^[a-f0-9]{32}$/.test(id))) throw Error('Invalid mailbox index');
    return [...new Set(ids)] as string[];
  },
  add(machine: string) { return this.change(machine, true); },
  remove(machine: string) { return this.change(machine, false); },
  change(machine: string, add: boolean) {
    if (Platform.OS !== 'android') return Promise.resolve();
    const next = writes.catch(() => {}).then(async () => {
      const ids = await this.load();
      if (ids.includes(machine) === add) return;
      const next = add ? [...new Set([...ids, machine])] : ids.filter(id => id !== machine);
      await SecureStore.setItemAsync(key, JSON.stringify(next), options);
    });
    writes = next; return next;
  },
};
