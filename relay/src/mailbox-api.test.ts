import { env, runInDurableObject } from 'cloudflare:test';
import { expect, it } from 'vitest';
import fixtures from '../../internal/mailbox/testdata/api.json';
import { hash, type Env } from './index';
declare module 'cloudflare:test' { interface ProvidedEnv extends Env {} }

const id = '11'.repeat(16), phone = '33'.repeat(16), token = '22'.repeat(32);
const device = '44'.repeat(32);
const values: Record<string, string> = {
  $machine: id, $phone: phone, $token: token, $device: device,
  $locked: '55'.repeat(32), $other: '66'.repeat(16),
};
type Step = {
  path: string; body: Record<string, unknown>; status: number; json?: unknown;
  headers?: Record<string, string>; largeHeader?: number; method?: string;
  scheme?: string; padding?: number;
};
const cases = fixtures as { name: string; steps: Step[] }[];
for (const scenario of cases) it('shared API: ' + scenario.name, async () => {
  const relay = env.RELAY.get(env.RELAY.newUniqueId());
  const machineHash = await hash(token), deviceHash = await hash(device);
  await runInDurableObject(relay, (_, state) => {
    state.storage.sql.exec('INSERT INTO machines VALUES(?,?)', id, machineHash);
    const other = '66'.repeat(16);
    state.storage.sql.exec('INSERT INTO devices VALUES(?,?,?),(?,?,?),(?,?,?)',
      id, phone, deviceHash, id, other, machineHash, other, phone, machineHash);
  });
  for (const step of scenario.steps) {
    const body = { id, phone, token, ...Object.fromEntries(Object.entries(step.body).map(
      ([key, value]) => [key, typeof value === 'string' ? values[value] ?? value : value],
    )) };
    const headers = new Headers(step.headers);
    if (step.largeHeader) headers.set('X-Large', 'x'.repeat(step.largeHeader));
    const method = step.method ?? 'POST';
    const response = await relay.fetch(`${step.scheme ?? 'https'}://relay.test${step.path}`, {
      method, headers, ...(method === 'GET' ? {} : { body: step.padding ? 'x'.repeat(step.padding) : JSON.stringify(body) }),
    });
    expect(response.status, step.path).toBe(step.status);
    if ('json' in step) expect(await response.json(), step.path).toEqual(step.json);
  }
});
