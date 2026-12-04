import * as Notifications from 'expo-notifications';
import { AndroidImportance } from 'expo-notifications';
import * as SecureStore from 'expo-secure-store';
import { registerBackgroundDelivery } from './background';
import { Platform } from 'react-native';
export interface PushRegistration { address: string; token: string; handle: string; secret: string; machines: string[] }
const key = 'partyline.push.registrations.v1';
let lastToken: string | undefined;
const options = { keychainAccessible: SecureStore.WHEN_UNLOCKED_THIS_DEVICE_ONLY, requireAuthentication: false };
function nativeToken(token: Notifications.DevicePushToken): string | undefined {
  if (token.type !== Platform.OS || typeof token.data !== 'string') return;
  if (token.type === 'ios' && /^[a-fA-F0-9]{64}$/.test(token.data)) return token.data.toLowerCase();
  if (token.type === 'android' && /^[A-Za-z0-9_:.-]{1,2048}$/.test(token.data)) return token.data;
}
export const pushDevice = {
  provider: () => Platform.OS === 'android' ? 'fcm' : 'apns',
  async token(ask: boolean): Promise<string | undefined> {
    if (Platform.OS !== 'ios' && Platform.OS !== 'android') return;
    if (Platform.OS === 'android') {
      await Notifications.setNotificationChannelAsync('partyline-activity', {
        name: 'Message activity', importance: AndroidImportance.HIGH,
      });
    }
    let permission = await Notifications.getPermissionsAsync();
    if (!permission.granted && ask) permission = await Notifications.requestPermissionsAsync();
    if (!permission.granted) return;
    const token = nativeToken(await Notifications.getDevicePushTokenAsync());
    if (!token) throw Error('Push unavailable');
    await registerBackgroundDelivery();
    lastToken = token;
    return lastToken;
  },
  listen(change: (token: string) => void) {
    return Notifications.addPushTokenListener(token => {
      const value = nativeToken(token);
      if (!value) return;
      if (value === lastToken) return;
      lastToken = value; change(value);
    });
  },
  async load(): Promise<PushRegistration[]> { return JSON.parse(await SecureStore.getItemAsync(key, options) ?? '[]'); },
  async save(value: PushRegistration[]) { await SecureStore.setItemAsync(key, JSON.stringify(value), options); },
  async post(address: string, path: string, body: object) {
    const url = new URL(address);
    if (url.protocol !== 'https:' || url.origin !== address) throw Error('Push unavailable');
    const response = await fetch(`${address}/${path}`, { method: 'POST', redirect: 'error',
      headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), signal: AbortSignal.timeout(10000) });
    if (path === 'delete' && response.status === 401) return {}; // Already removed (including a dead token).
    if (!response.ok) throw Error('Push unavailable');
    if (path === 'delete') return {};
    const text = await response.text();
    if (text.length > 4096) throw Error('Push unavailable');
    return JSON.parse(text);
  },
};
