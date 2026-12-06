import { backgroundMachines } from './background-settings';
import { requireNativeModule } from 'expo';
import { defaultDatabaseDirectory, openDatabaseAsync } from 'expo-sqlite';
import * as SecureStore from 'expo-secure-store';
import { bytesToHex } from '@noble/hashes/utils';
import { sha256 } from '@noble/hashes/sha256';
import { sharedSettings } from './inbox';
import { MailboxStore } from './store';
import { SerializedSQLite } from './sqlite';
import { messageCipher } from './cipher';
import type { MailboxTransport } from './sync';
import type { PairedComputer } from '../storage';
const options = { keychainAccessible: SecureStore.AFTER_FIRST_UNLOCK_THIS_DEVICE_ONLY, requireAuthentication: false };
export interface DeliverySetting { token: string; on: boolean; phone?: string; relay?: string }
const settingKey = (machine: string) => {
  if (!/^[a-f0-9]{32}$/.test(machine)) throw Error('Invalid computer id');
  return `partyline.mailbox.token.v1.${machine}`;
};
export const deliverySettings = {
  async load(machine: string, phone?: string): Promise<DeliverySetting | undefined> {
    const key = settingKey(machine);
    let raw = await sharedSettings.get(machine);
    if (!raw) {
      raw = await SecureStore.getItemAsync(key, options);
      if (raw && sharedSettings.enabled) {
        // Copy successfully before deleting the old item. Only mailbox settings cross this boundary.
        const old = JSON.parse(raw);
        if (typeof old.on !== 'boolean' || !/^[a-f0-9]{64}$/.test(old.token)) throw Error('Saved delivery setting is damaged');
        raw = JSON.stringify({ token: old.token, on: old.on, phone: old.phone });
        await sharedSettings.set(machine, raw);
      }
    }
    if (raw && sharedSettings.enabled) await SecureStore.deleteItemAsync(key, options);
    if (!raw) return;
    const setting = JSON.parse(raw);
    if (typeof setting.on !== 'boolean' || !/^[a-f0-9]{64}$/.test(setting.token)) throw Error('Saved delivery setting is damaged');
    if (phone !== undefined && setting.phone !== phone) return;
    return setting;
  },
  async save(machine: string, on: boolean, phone?: string, relay?: string): Promise<DeliverySetting> {
    const old = await this.load(machine, phone);
    const setting = { phone, relay: relay ?? old?.relay, token: old?.token ?? bytesToHex(crypto.getRandomValues(new Uint8Array(32))), on };
    if (sharedSettings.enabled) await sharedSettings.set(machine, JSON.stringify(setting));
    else {
      await backgroundMachines.add(machine);
      await SecureStore.setItemAsync(settingKey(machine), JSON.stringify(setting), options);
    }
    return setting;
  },
  async forget(machine: string) {
    await sharedSettings.forget(machine); await SecureStore.deleteItemAsync(settingKey(machine), options);
    await backgroundMachines.remove(machine);
  },
};
export const tokenDigest = (token: string) => bytesToHex(sha256(new TextEncoder().encode(token)));
let opening: Promise<MailboxStore> | undefined;
export function deviceMailbox(): Promise<MailboxStore> {
  opening ??= (async () => {
    const directory = `${defaultDatabaseDirectory}/partyline-mailbox-v1`;
    // Fail closed on binaries without the permission bridge; never create a permissive DB.
    await requireNativeModule('MailboxFiles').prepare(directory);
    const db = await openDatabaseAsync('messages.sqlite', {}, directory);
    const store = new MailboxStore(new SerializedSQLite(db), messageCipher);
    await store.initialize();
    return store;
  })().catch(error => { opening = undefined; throw error; });
  return opening;
}
export function mailboxTransport(computer: Pick<PairedComputer, 'machine' | 'phone' | 'relay'>, token: string): MailboxTransport {
  const origin = new URL(computer.relay);
  if (origin.protocol !== 'https:' || origin.origin !== computer.relay) throw Error('Invalid mailbox relay');
  async function post(path: string, extra: object) {
    try {
      const response = await fetch(`${origin.origin}/mailbox/${path}`, {
        method: 'POST', redirect: 'error', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ id: computer.machine, phone: computer.phone, token, ...extra }),
        signal: AbortSignal.timeout(15000),
      });
      if (!response.ok) throw Error();
      const body = await response.text();
      if (body.length > 524288) throw Error();
      return JSON.parse(body);
    } catch { throw Error('Mailbox could not be reached. Saved messages are kept.'); }
  }
  return {
    list: after => post('list', { after }),
    async ack(seq) { const result = await post('ack', { seq }); if (result.ack !== seq) throw Error('Mailbox acknowledgement was not confirmed'); },
  };
}
