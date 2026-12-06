import * as Notifications from 'expo-notifications';
import * as TaskManager from 'expo-task-manager';
import { Platform } from 'react-native';
import { backgroundMachines } from './background-settings';
import { deliverySettings, deviceMailbox, mailboxTransport } from './device';
import { MailboxSync } from './sync';
import { mailboxWork } from './work';
export const backgroundDeliveryTask = 'partyline-mailbox-delivery-v1';

export async function registerBackgroundDelivery() {
  if (Platform.OS === 'android') await Notifications.registerTaskAsync(backgroundDeliveryTask);
}

/** Payload is only a wake-up hint. Addresses, routes and tokens come from private settings. */
export async function receiveBackgroundDelivery(data: Notifications.NotificationTaskPayload) {
  if (Platform.OS !== 'android' || !data || 'actionIdentifier' in data || data.notification !== null) return;
  try {
    if (typeof data.data?.dataString !== 'string') return;
    const hint = JSON.parse(data.data.dataString);
    if (hint?.partyline !== 'activity') return;
    let alerted = false;
    for (const machine of await backgroundMachines.load()) {
      try {
        await mailboxWork(machine, async () => {
          const setting = await deliverySettings.load(machine);
          if (!setting?.on || !setting.phone || !/^[a-f0-9]{32}$/.test(setting.phone) || !setting.relay) return;
          if (!alerted) {
            alerted = true;
            // Show promptly even if the relay is offline or Android ends the task early.
            await Notifications.scheduleNotificationAsync({
              identifier: 'partyline-activity',
              content: { title: 'Partyline', body: 'New activity is available.', sound: 'default' },
              trigger: { channelId: 'partyline-activity' },
            }).catch(() => {});
          }
          const transport = mailboxTransport({ machine, phone: setting.phone, relay: setting.relay }, setting.token);
          const store = await deviceMailbox();
          // No pairing or decryption keys are loaded; MailboxSync commits ciphertext before ack.
          await new MailboxSync(`${machine}:${setting.phone}`, store, transport).run();
        });
      } catch { /* Keep other mailboxes working. Failed saves are never acknowledged. */ }
    }
  } catch { /* Never log payloads, credentials, response bodies or native errors. Open catches up. */ }
}

// Module scope is required for headless startup. Import this module from the root layout.
if (Platform.OS === 'android') {
  TaskManager.defineTask<Notifications.NotificationTaskPayload>(backgroundDeliveryTask, async ({ data, error }) => {
    if (!error) await receiveBackgroundDelivery(data);
  });
}
