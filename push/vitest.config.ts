import { defineWorkersConfig } from '@cloudflare/vitest-pool-workers/config';
// Match relay's pinned pool/runtime, without changing the deployment date.
export default defineWorkersConfig({test: {
  include: ['src/**/*.test.ts'],
  poolOptions: {workers: {isolatedStorage: false, singleWorker: true,
    wrangler: {configPath: './wrangler.jsonc'},
    miniflare: {compatibilityDate: '2024-12-30', compatibilityFlags: ['nodejs_compat']},
  }},
}});
