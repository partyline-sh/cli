import { expect, it } from 'vitest';
import pkg from '../package.json';
import relay from '../../relay/package.json';
import configuration from '../wrangler.jsonc?raw';
import index from './index.ts?raw';
import store from './store.ts?raw';
import security from './security.ts?raw';
import providers from './providers.ts?raw';
it('uses only relay packages and disables request logs, traces, tails and credential vars', () => {
  expect('dependencies' in pkg).toBe(false);
  for (const [name, version] of Object.entries(pkg.devDependencies)) {
    expect(relay.devDependencies[name as keyof typeof relay.devDependencies]).toBe(version);
  }
  const config = JSON.parse(configuration);
  expect(config.observability).toMatchObject({enabled: false,
    logs: {enabled: false, invocation_logs: false, persist: false},
    traces: {enabled: false, persist: false}});
  expect(config.tail_consumers).toEqual([]);
  expect(config.vars).toBeUndefined();
  expect(config.analytics_engine_datasets).toBeUndefined();
  for (const source of [index, store, security, providers]) {
    expect(source).not.toMatch(/console\s*\.|node:fs|localStorage/);
  }
});
