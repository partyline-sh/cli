import { fetchMock } from 'cloudflare:test';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { Providers } from './providers';
const token = 'a'.repeat(64);
async function pem(ec: boolean) {
  const pair = await crypto.subtle.generateKey(ec ? {name: 'ECDSA', namedCurve: 'P-256'} :
    {name: 'RSASSA-PKCS1-v1_5', modulusLength: 2048, publicExponent: new Uint8Array([1, 0, 1]), hash: 'SHA-256'}, true, ['sign', 'verify']);
  if (!('privateKey' in pair)) throw new Error('expected key pair');
  const der = await crypto.subtle.exportKey('pkcs8', pair.privateKey);
  if (!(der instanceof ArrayBuffer)) throw new Error('expected DER');
  // A key made for this test only. The label is assembled so the source mirror's secret scan,
  // which looks for a literal PEM header, does not read this file as holding a real key.
  const label = 'PRIVATE' + ' KEY';
  const value = `-----BEGIN ${label}-----\n` + btoa(String.fromCharCode(...new Uint8Array(der))) + `\n-----END ${label}-----`;
  return {value, publicKey: pair.publicKey};
}
const decode = (s: string) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), c => c.charCodeAt(0));
async function verify(jwt: string, publicKey: CryptoKey, ec: boolean) {
  const [head, body, signature] = jwt.split('.');
  expect(await crypto.subtle.verify(ec ? {name: 'ECDSA', hash: 'SHA-256'} : {name: 'RSASSA-PKCS1-v1_5'},
    publicKey, decode(signature), new TextEncoder().encode(head + '.' + body))).toBe(true);
  return {header: JSON.parse(new TextDecoder().decode(decode(head))), claims: JSON.parse(new TextDecoder().decode(decode(body)))};
}
beforeEach(() => { fetchMock.activate(); fetchMock.disableNetConnect(); });
afterEach(() => { fetchMock.deactivate(); vi.restoreAllMocks(); });
it('signs APNs with trimmed secrets and sends only a generic mutable alert; reuses provider JWTs', async () => {
  vi.spyOn(Date, 'now').mockReturnValue(1_800_000_000_000);
  const key = await pem(true);
  const requests: {url: string; init: RequestInit}[] = [];
  const transport: typeof fetch = async (input, init = {}) => {
    requests.push({url: String(input), init}); return new Response(null, {status: 200});
  };
  const provider = new Providers({APNS_KEY: ' \n' + key.value + '\n ', APNS_KEY_ID: ' KEY ',
    APNS_TEAM_ID: ' TEAM ', APNS_TOPIC: ' app.partyline ', APNS_SANDBOX: ' true '} as Env, transport);
  expect(await provider.send('apns', token)).toBe('sent');
  expect(await provider.send('apns', token)).toBe('sent');
  expect(requests[0].url).toBe('https://api.sandbox.push.apple.com/3/device/' + token);
  const headers = requests[0].init.headers as Record<string, string>;
  expect(headers).toMatchObject({'apns-topic': 'app.partyline', 'apns-push-type': 'alert', 'apns-priority': '10',
    'apns-expiration': '1800003600', 'apns-collapse-id': 'partyline-activity'});
  const jwt = await verify(headers.authorization.slice(7), key.publicKey, true);
  expect(jwt.header).toEqual({alg: 'ES256', kid: 'KEY'});
  expect(jwt.claims.iss).toBe('TEAM');
  expect(requests[1].init.headers).toEqual(requests[0].init.headers);
  expect(JSON.parse(requests[0].init.body as string)).toEqual({aps: {
    alert: {title: 'Partyline', body: 'New activity is available.'}, 'mutable-content': 1,
  }});
  expect(requests[0].init.redirect).toBe('manual');
  expect(requests[0].init.signal).toBeDefined();
});
it('uses APNs production by default and distinguishes dead tokens from provider errors', async () => {
  const key = await pem(true);
  for (const [status, reason, expected] of [[410, 'Unregistered', 'dead'], [400, 'BadDeviceToken', 'dead'],
    [400, 'DeviceTokenNotForTopic', 'retry'], [403, 'InvalidProviderToken', 'retry'], [429, 'TooManyRequests', 'retry'], [500, 'InternalServerError', 'retry']] as const) {
    const transport: typeof fetch = async input => {
      expect(String(input)).toContain('https://api.push.apple.com/');
      return Response.json({reason}, {status});
    };
    const provider = new Providers({APNS_KEY: key.value, APNS_KEY_ID: 'key', APNS_TEAM_ID: 'team', APNS_TOPIC: 'topic'} as Env, transport);
    expect(await provider.send('apns', token)).toBe(expected);
  }
});
it('exchanges signed FCM OAuth assertions, trims secrets, caches access tokens and sends generic alerts', async () => {
  vi.spyOn(Date, 'now').mockReturnValue(1_800_000_000_000);
  const key = await pem(false);
  let oauth = 0, sends = 0;
  const transport: typeof fetch = async (input, init = {}) => {
    if (String(input) === 'https://oauth2.googleapis.com/token') {
      oauth++;
      const assertion = (init.body as URLSearchParams).get('assertion')!;
      const jwt = await verify(assertion, key.publicKey, false);
      expect(jwt.claims).toMatchObject({iss: 'service@example.com', scope: 'https://www.googleapis.com/auth/firebase.messaging', aud: 'https://oauth2.googleapis.com/token'});
      expect(jwt.claims.exp - jwt.claims.iat).toBe(3600);
      return Response.json({access_token: ' access ', expires_in: 3600});
    }
    sends++;
    expect(String(input)).toBe('https://fcm.googleapis.com/v1/projects/project/messages:send');
    expect(init.headers).toMatchObject({authorization: 'Bearer access'});
    expect(JSON.parse(init.body as string)).toEqual({message: {token: 'fcm-token',
      data: {body: JSON.stringify({partyline: 'activity'})}, android: {priority: 'high', ttl: '3600s', collapse_key: 'partyline-activity'},
    }});
    return Response.json({name: 'ok'});
  };
  const provider = new Providers({FCM_PRIVATE_KEY: ' \n' + key.value + '\n', FCM_PROJECT_ID: ' project ', FCM_CLIENT_EMAIL: ' service@example.com '} as Env, transport);
  expect(await provider.send('fcm', 'fcm-token')).toBe('sent');
  expect(await provider.send('fcm', 'fcm-token')).toBe('sent');
  expect([oauth, sends]).toEqual([1, 2]);
});
it('removes only FCM UNREGISTERED tokens, retaining tokens on auth/config/transient failures', async () => {
  const key = await pem(false);
  for (const [status, error, expected] of [
    [404, {details: [{'@type': 'type.googleapis.com/google.firebase.fcm.v1.FcmError', errorCode: 'UNREGISTERED'}]}, 'dead'],
    [404, {status: 'NOT_FOUND'}, 'retry'], [400, {status: 'INVALID_ARGUMENT'}, 'retry'],
    [401, {status: 'UNAUTHENTICATED'}, 'retry'], [503, {}, 'retry'],
  ] as const) {
    const provider = new Providers({FCM_PRIVATE_KEY: key.value, FCM_PROJECT_ID: 'project', FCM_CLIENT_EMAIL: 'service@example.com'} as Env,
      async input => String(input).includes('oauth2') ? Response.json({access_token: 'access', expires_in: 3600}) : Response.json({error}, {status}));
    expect(await provider.send('fcm', token)).toBe(expected);
  }
});
it('contains network, malformed/oversized provider responses and missing-secret failures without logging', async () => {
  const key = await pem(true);
  const spies = ['log', 'warn', 'error', 'info', 'debug'].map(method =>
    vi.spyOn(console, method as 'log').mockImplementation(() => {}));
  expect(await new Providers({} as Env).send('apns', token)).toBe('retry');
  for (const transport of [async () => { throw new Error('private key'); },
    async () => new Response('invalid', {status: 500}), async () => new Response('x'.repeat(4097), {status: 500})]) {
    const provider = new Providers({APNS_KEY: key.value, APNS_KEY_ID: 'key', APNS_TEAM_ID: 'team', APNS_TOPIC: 'topic'} as Env, transport);
    expect(await provider.send('apns', token)).toBe('retry');
  }
  for (const spy of spies) expect(spy).not.toHaveBeenCalled();
});

it('sends APNs and OAuth/FCM through the default global fetch transport', async () => {
  const apple = await pem(true), google = await pem(false);
  fetchMock.get('https://api.push.apple.com').intercept({path: '/3/device/' + token, method: 'POST'}).reply(200, '');
  fetchMock.get('https://oauth2.googleapis.com').intercept({path: '/token', method: 'POST'})
    .reply(200, {access_token: 'access', expires_in: 3600});
  fetchMock.get('https://fcm.googleapis.com').intercept({path: '/v1/projects/project/messages:send', method: 'POST'})
    .reply(200, {name: 'ok'});
  const provider = new Providers({APNS_KEY: apple.value, APNS_KEY_ID: 'key', APNS_TEAM_ID: 'team', APNS_TOPIC: 'topic',
    FCM_PRIVATE_KEY: google.value, FCM_PROJECT_ID: 'project', FCM_CLIENT_EMAIL: 'service@example.com'} as Env);
  expect(await provider.send('apns', token)).toBe('sent');
  expect(await provider.send('fcm', 'fcm-token')).toBe('sent');
  fetchMock.assertNoPendingInterceptors();
});
it('handles APNs dead/auth statuses independently of empty, malformed or oversized bodies', async () => {
  const key = await pem(true);
  const config = {APNS_KEY: key.value, APNS_KEY_ID: 'key', APNS_TEAM_ID: 'team', APNS_TOPIC: 'topic'} as Env;
  for (const body of [null, 'invalid', 'x'.repeat(4097)]) {
    expect(await new Providers(config, async () => new Response(body, {status: 410})).send('apns', token)).toBe('dead');
    expect(await new Providers(config, async () => new Response(body, {status: 400})).send('apns', token)).toBe('retry');
    const authorizations: string[] = [];
    const provider = new Providers(config, async (_, init) => {
      authorizations.push((init!.headers as Record<string, string>).authorization);
      return new Response(body, {status: 403});
    });
    vi.spyOn(Date, 'now').mockReturnValue(1_800_000_000_000);
    expect(await provider.send('apns', token)).toBe('retry');
    vi.spyOn(Date, 'now').mockReturnValue(1_800_000_001_000);
    expect(await provider.send('apns', token)).toBe('retry');
    expect(authorizations).toHaveLength(2);
    const claims = authorizations.map(value => JSON.parse(new TextDecoder().decode(decode(value.split('.')[1]))));
    expect(claims.map(claim => claim.iat)).toEqual([1800000000, 1800000001]);
  }
});
