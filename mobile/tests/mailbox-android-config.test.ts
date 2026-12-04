import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import { expect, it, vi } from 'vitest';
import { backgroundMachines } from '../src/runtime/mailbox/background-settings';
const mock = vi.hoisted(() => ({ values: new Map<string, string>(), os: 'android' }));
vi.mock('react-native', () => ({ Platform: { get OS() { return mock.os; } } }));
vi.mock('expo-secure-store', () => ({ AFTER_FIRST_UNLOCK_THIS_DEVICE_ONLY: 'after-unlock',
  getItemAsync: vi.fn(async (key: string) => mock.values.get(key) ?? null),
  setItemAsync: vi.fn(async (key: string, value: string) => { mock.values.set(key, value); }) }));
it('indexes only machine IDs in SecureStore without losing concurrent opt-ins', async () => {
  await Promise.all([backgroundMachines.add('a'.repeat(32)), backgroundMachines.add('b'.repeat(32))]);
  await backgroundMachines.add('a'.repeat(32));
  expect(await backgroundMachines.load()).toEqual(['a'.repeat(32), 'b'.repeat(32)]);
  await backgroundMachines.remove('a'.repeat(32));
  expect(await backgroundMachines.load()).toEqual(['b'.repeat(32)]);
  const secure = await import('expo-secure-store');
  expect(secure.setItemAsync).toHaveBeenLastCalledWith('partyline.mailbox.background.v1', expect.any(String),
    { keychainAccessible: 'after-unlock', requireAuthentication: false });
  mock.os = 'ios'; expect(await backgroundMachines.load()).toEqual([]);
  mock.os = 'android'; mock.values.set('partyline.mailbox.background.v1', '["invalid"]');
  await expect(backgroundMachines.load()).rejects.toThrow('Invalid mailbox index');
});
it('omits Firebase when absent and includes the local ignored file when supplied', () => {
  // Evaluate the real CommonJS config with a fake filesystem, without writing credentials.
  const source = readFileSync(new URL('../app.config.js', import.meta.url), 'utf8');
  const config = JSON.parse(readFileSync(new URL('../app.json', import.meta.url), 'utf8')).expo;
  const require = createRequire(import.meta.url);
  function evaluate(present: boolean) {
    const module = { exports: (_input: { config: typeof config }) => config };
    new Function('require', 'module', '__dirname', source)((name: string) => name === 'node:fs' ? { existsSync: () => present } : require(name), module, '/app');
    return module.exports({ config });
  }
  const absent = evaluate(false), present = evaluate(true);
  expect(absent.android.googleServicesFile).toBeUndefined();
  expect(present.android.googleServicesFile).toBe('./google-services.json');
  expect(absent.android.package).toBe('sh.partyline.mobile');
  expect(absent.plugins).toEqual(config.plugins);
  expect(readFileSync(new URL('../.gitignore', import.meta.url), 'utf8')).toContain('/google-services.json');
});
