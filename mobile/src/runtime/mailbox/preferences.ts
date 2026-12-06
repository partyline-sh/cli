import type { Database } from './database';
import type { Cipher } from './store';
export interface ConversationPreference { read?: Record<string, number>; muted?: boolean; pending?: boolean }
export type ConversationPreferences = Record<string, ConversationPreference>;
/** Read and alert preferences live encrypted in the existing mailbox database. */
export class MailboxPreferences {
  private work: Promise<unknown> = Promise.resolve();
  constructor(private db: Database, private cipher: Cipher) {}
  async idle() { await this.work.catch(() => {}); }
  async load(machine: string): Promise<ConversationPreferences> {
    const row = await this.db.getFirstAsync<{ body: string }>('SELECT body FROM mailbox_preferences WHERE machine=?', machine);
    return row ? this.cipher.decrypt(`${machine}:preferences`, row.body) : {};
  }
  change(machine: string, change: (value: ConversationPreferences) => void): Promise<ConversationPreferences> {
    const next = this.work.catch(() => {}).then(async () => {
      const value = await this.load(machine); change(value);
      const body = await this.cipher.encrypt(`${machine}:preferences`, value);
      await this.db.runAsync('INSERT OR REPLACE INTO mailbox_preferences(machine,body) VALUES(?,?)', machine, body);
      return value;
    });
    this.work = next; return next;
  }
}
