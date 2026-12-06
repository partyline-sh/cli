import { env, fetchMock } from 'cloudflare:test';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import worker from './index';
import { random } from './security';
const request = (body: string, options: RequestInit = {}, path = '/register') =>
  worker.fetch(new Request('https://push.test' + path, {method: 'POST',
    headers: {'Content-Type': 'application/json'}, body, ...options}), env);
beforeEach(() => { fetchMock.activate(); fetchMock.disableNetConnect(); });
afterEach(() => { vi.restoreAllMocks(); fetchMock.deactivate(); });
it('rejects invalid routes, methods, HTTP, query credentials and non-JSON', async () => {
  expect((await request('{}', {}, '/missing')).status).toBe(404);
  expect((await worker.fetch(new Request('https://push.test/register'), env)).status).toBe(405);
  expect((await worker.fetch(new Request('http://push.test/register', {method: 'POST'}), env)).status).toBe(400);
  expect((await request('{}', {}, '/register?secret=hidden')).status).toBe(400);
  expect((await request('{}', {headers: {'Content-Type': 'text/plain'}})).status).toBe(415);
});
it('bounds headers and streamed UTF-8 bodies without trusting Content-Length', async () => {
  expect((await request('{}', {headers: {'Content-Type': 'application/json', large: 'x'.repeat(4096)}})).status).toBe(431);
  expect((await request('x'.repeat(4097))).status).toBe(413);
  const stream = new ReadableStream<Uint8Array>({start(c) {
    c.enqueue(new Uint8Array(3000)); c.enqueue(new Uint8Array(1097)); c.close();
  }});
  expect((await request('', {body: stream, headers: {'Content-Type': 'application/json', 'Content-Length': '1'}})).status).toBe(413);
  expect((await request('é'.repeat(2049))).status).toBe(413);
  expect((await request('x'.repeat(4096))).status).toBe(400);
});
it('rejects malformed JSON, unknown fields, message data and invalid token/credential shapes', async () => {
  for (const body of ['{', 'null', '[]', '{}', '1', '"x"']) expect((await request(body)).status).toBe(400);
  for (const body of [
    {provider: 'expo', token: random()}, {provider: ['fcm'], token: random()}, {provider: 'apns', token: 'x'},
    {provider: 'fcm', token: 'a b'}, {provider: 'fcm', token: 'x'.repeat(2049)},
    {provider: 'apns', token: random(), text: 'private message'},
  ]) expect((await request(JSON.stringify(body))).status).toBe(400);
  for (const path of ['/send', '/delete']) {
    for (const body of [{handle: 'bad', secret: random()}, {handle: random() + 'aa', secret: 'bad'},
      {handle: random() + 'aa', secret: random(), text: 'message'}]) {
      expect((await request(JSON.stringify(body), {}, path)).status).toBe(400);
    }
  }
  expect((await request(JSON.stringify({handle: random() + 'aa', secret: random(), conversation: 'session-name'}), {}, '/send')).status).toBe(400);
});
it('never logs credentials or invalid request contents, and prevents response caching', async () => {
  const spies = ['log', 'warn', 'error', 'info', 'debug'].map(method =>
    vi.spyOn(console, method as 'log').mockImplementation(() => {}));
  for (const body of ['{', JSON.stringify({provider: 'apns', token: random(), text: 'secret'})]) {
    const response = await request(body);
    expect(response.headers.get('Cache-Control')).toBe('no-store');
    expect(await response.text()).toBe('{}');
  }
  for (const spy of spies) expect(spy).not.toHaveBeenCalled();
});
