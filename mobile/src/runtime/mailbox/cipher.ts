import * as SecureStore from 'expo-secure-store';
import { base64 } from '@scure/base';
import { chacha20poly1305 } from '@noble/ciphers/chacha';
import type { Cipher } from './store';
const options = { keychainAccessible: SecureStore.WHEN_UNLOCKED_THIS_DEVICE_ONLY, requireAuthentication: false };
const encoder = new TextEncoder();
let writes: Promise<unknown> = Promise.resolve();
function key(create: boolean): Promise<Uint8Array> {
  const next = writes.catch(() => {}).then(async () => {
    const saved = await SecureStore.getItemAsync('partyline.mailbox.key.v1', options);
    if (saved) {
      const bytes = base64.decode(saved);
      if (bytes.length !== 32) throw Error('Saved message key is damaged');
      return bytes;
    }
    if (!create) throw Error('Unlock this phone to read saved messages');
    const bytes = crypto.getRandomValues(new Uint8Array(32));
    await SecureStore.setItemAsync('partyline.mailbox.key.v1', base64.encode(bytes), options);
    return bytes;
  });
  writes = next;
  return next;
}
const context = (s: string) => encoder.encode(`partyline.mailbox.local.v1:${s}`);
export const messageCipher: Cipher = {
  async unlock() { await key(true); },
  async encrypt(scope, value) {
    const secret = await key(true), nonce = crypto.getRandomValues(new Uint8Array(12));
    const payload = chacha20poly1305(secret, nonce, context(scope)).encrypt(encoder.encode(JSON.stringify(value)));
    return JSON.stringify({ nonce: base64.encode(nonce), payload: base64.encode(payload) });
  },
  async decrypt<T>(scope: string, body: string): Promise<T> {
    try {
      const e = JSON.parse(body), secret = await key(false);
      const plain = chacha20poly1305(secret, base64.decode(e.nonce), context(scope)).decrypt(base64.decode(e.payload));
      return JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(plain));
    } catch { throw Error('Saved messages could not be opened. Unlock this phone and retry.'); }
  },
};
