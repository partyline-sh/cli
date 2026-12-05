import { boundedJSON } from './security';
export type ProviderName = 'apns' | 'fcm';
export type Delivery = 'sent' | 'dead' | 'retry';
export interface Provider { send(provider: ProviderName, token: string): Promise<Delivery> }
const alert = {title: 'Partyline', body: 'New activity is available.'};
const aps = {alert, 'mutable-content': 1};
const pendingHeaders = () => ({'apns-expiration': String(Math.floor(Date.now() / 1000) + 3600),
  'apns-collapse-id': 'partyline-activity'});
const encode = (value: string | ArrayBuffer) => btoa(typeof value === 'string' ? value :
  String.fromCharCode(...new Uint8Array(value))).replace(/=/g, '').replace(/\+/g, '-').replace(/\//g, '_');
const json64 = (value: unknown) => encode(JSON.stringify(value));

async function jwt(pem: string, claims: object, kid?: string): Promise<string> {
  const ec = !!kid;
  const algorithm = ec ? {name: 'ECDSA', namedCurve: 'P-256'} :
    {name: 'RSASSA-PKCS1-v1_5', hash: 'SHA-256'};
  const binary = atob(pem.replace(/-----[^-]+-----/g, '').replace(/\s/g, ''));
  const key = await crypto.subtle.importKey('pkcs8', Uint8Array.from(binary, c => c.charCodeAt(0)),
    algorithm, false, ['sign']);
  const data = json64({alg: ec ? 'ES256' : 'RS256', ...(kid ? {kid} : {})}) + '.' + json64(claims);
  const signature = await crypto.subtle.sign(ec ? {name: 'ECDSA', hash: 'SHA-256'} : algorithm,
    key, new TextEncoder().encode(data));
  return data + '.' + encode(signature);
}

export class Providers implements Provider {
  private apple?: {value: string; until: number};
  private google?: {value: string; until: number};
  constructor(private env: Env, private transport: typeof fetch = (input, init) => fetch(input, init)) {}
  private secret(name: keyof Env): string {
    const value = this.env[name];
    if (typeof value !== 'string' || !value.trim()) throw new Error('provider unavailable');
    return value.trim();
  }
  private async request(url: string, init: RequestInit): Promise<Response> {
    return this.transport(url, {...init, redirect: 'manual', signal: AbortSignal.timeout(10_000)});
  }
  async send(provider: ProviderName, token: string): Promise<Delivery> {
    try { return provider === 'apns' ? await this.apns(token) : await this.fcm(token); }
    catch { return 'retry'; }
  }
  private async apns(token: string): Promise<Delivery> {
    const now = Math.floor(Date.now() / 1000);
    if (!this.apple || this.apple.until <= now) this.apple = {
      value: await jwt(this.secret('APNS_KEY'), {iss: this.secret('APNS_TEAM_ID'), iat: now},
        this.secret('APNS_KEY_ID')), until: now + 3000,
    };
    const host = this.env.APNS_SANDBOX?.trim() === 'true' ? 'api.sandbox.push.apple.com' : 'api.push.apple.com';
    const response = await this.request(`https://${host}/3/device/${token}`, {
      method: 'POST', headers: {'authorization': 'bearer ' + this.apple.value,
        'apns-topic': this.secret('APNS_TOPIC'), 'apns-push-type': 'alert',
        'apns-priority': '10', ...pendingHeaders(), 'content-type': 'application/json'},
      body: JSON.stringify({aps}),
    });
    if (response.ok) { await response.body?.cancel(); return 'sent'; }
    if (response.status === 403) this.apple = undefined;
    if (response.status !== 400) {
      await response.body?.cancel();
      return response.status === 410 ? 'dead' : 'retry';
    }
    try {
      const error = await boundedJSON(new Request('https://response.invalid', {method: 'POST', body: response.body}));
      return error.reason === 'BadDeviceToken' ? 'dead' : 'retry';
    } catch { return 'retry'; }
  }
  private async accessToken(): Promise<string> {
    const now = Math.floor(Date.now() / 1000);
    if (this.google && this.google.until > now) return this.google.value;
    const assertion = await jwt(this.secret('FCM_PRIVATE_KEY'), {
      iss: this.secret('FCM_CLIENT_EMAIL'), scope: 'https://www.googleapis.com/auth/firebase.messaging',
      aud: 'https://oauth2.googleapis.com/token', iat: now, exp: now + 3600,
    });
    const response = await this.request('https://oauth2.googleapis.com/token', {method: 'POST',
      body: new URLSearchParams({grant_type: 'urn:ietf:params:oauth:grant-type:jwt-bearer', assertion})});
    const body = await boundedJSON(new Request('https://response.invalid', {method: 'POST', body: response.body}));
    if (!response.ok || typeof body.access_token !== 'string' || !body.access_token.trim() ||
        typeof body.expires_in !== 'number' || body.expires_in <= 60) throw new Error('oauth');
    this.google = {value: body.access_token.trim(), until: now + Math.min(body.expires_in, 3600) - 60};
    return this.google.value;
  }
  private async fcm(token: string): Promise<Delivery> {
    const project = this.secret('FCM_PROJECT_ID');
    const access = await this.accessToken();
    const response = await this.request(`https://fcm.googleapis.com/v1/projects/${encodeURIComponent(project)}/messages:send`, {
      method: 'POST', headers: {authorization: 'Bearer ' + access, 'content-type': 'application/json'},
      body: JSON.stringify({message: {token, data: {body: JSON.stringify({partyline: 'activity'})},
        android: {priority: 'high', ttl: '3600s', collapse_key: 'partyline-activity'}}}),
    });
    if (response.ok) { await response.body?.cancel(); return 'sent'; }
    if (response.status === 401) this.google = undefined;
    const body = await boundedJSON(new Request('https://response.invalid', {method: 'POST', body: response.body}));
    const error = body.error as {details?: {['@type']?: string; errorCode?: string}[]} | undefined;
    return Array.isArray(error?.details) && error.details.some(d =>
      d['@type'] === 'type.googleapis.com/google.firebase.fcm.v1.FcmError' && d.errorCode === 'UNREGISTERED') ? 'dead' : 'retry';
  }
}
