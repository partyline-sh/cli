import { clientAddress } from '../../relay/src/client-address';
import { boundedJSON, digest, isHex, reply } from './security';
export { PushStore } from './store';

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    const url = new URL(request.url);
    if (url.protocol !== 'https:') return reply(400);
    if (!['/register', '/send', '/delete'].includes(url.pathname)) return reply(404);
    if (request.method !== 'POST') return reply(405);
    let headerSize = 0;
    for (const [key, value] of request.headers) headerSize += key.length + value.length + 4;
    if (headerSize > 4096) return reply(431);
    if (url.search) return reply(400);
    if (request.headers.get('Content-Type')?.split(';')[0].trim() !== 'application/json') return reply(415);
    try {
      const body = await boundedJSON(request);
      if (url.pathname === '/register') {
        if (Object.keys(body).sort().join() !== 'provider,token' ||
            (body.provider !== 'apns' && body.provider !== 'fcm') || typeof body.token !== 'string' ||
            (body.provider === 'apns' ? !/^[a-fA-F0-9]{64}$/.test(body.token) :
              !/^[A-Za-z0-9_:.-]{1,2048}$/.test(body.token))) return reply(400);
        const address = await digest(clientAddress(request.headers.get('CF-Connecting-IP')));
        const limiter = env.PUSH.get(env.PUSH.idFromName('address:' + address));
        if (!await limiter.allowRegistration()) return reply(429);
        const token = body.provider === 'apns' ? body.token.toLowerCase() : body.token;
        const shard = (await digest(body.provider + ':' + token)).slice(0, 2);
        return await env.PUSH.get(env.PUSH.idFromName('tokens:' + shard))
          .register(shard, body.provider as 'apns' | 'fcm', token);
      }
      const send = url.pathname === '/send';
      if (Object.keys(body).sort().join() !== (send ? 'conversation,handle,secret' : 'handle,secret') ||
          !isHex(body.handle, 66) || !isHex(body.secret, 64) ||
          (send && !isHex(body.conversation, 64))) return reply(400);
      const store = env.PUSH.get(env.PUSH.idFromName('tokens:' + body.handle.slice(0, 2)));
      return send ? await store.send(body.handle, body.secret, body.conversation as string) :
        await store.remove(body.handle, body.secret);
    } catch (error) {
      // Never serialize exception details: provider failures may contain credentials.
      return reply(error instanceof RangeError ? 413 : (error instanceof SyntaxError || error instanceof TypeError) ? 400 : 503);
    }
  },
} satisfies ExportedHandler<Env>;
