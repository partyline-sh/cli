// Bindings mirror wrangler.jsonc; optional values are Worker secrets, never vars.
interface Env {
  PUSH: DurableObjectNamespace<import('./src/store').PushStore>;
  APNS_KEY?: string;
  APNS_KEY_ID?: string;
  APNS_TEAM_ID?: string;
  APNS_TOPIC?: string;
  APNS_SANDBOX?: string;
  FCM_PROJECT_ID?: string;
  FCM_CLIENT_EMAIL?: string;
  FCM_PRIVATE_KEY?: string;
}

declare module '*?raw' { const source: string; export default source; }
