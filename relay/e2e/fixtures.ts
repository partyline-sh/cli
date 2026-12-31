import { test as base, type APIRequestContext } from "@playwright/test";

export { expect } from "@playwright/test";
export type { APIRequestContext, Page } from "@playwright/test";

// `request` sends every call on a new connection. Playwright's request context pools idle sockets
// with no idle timeout of its own, and workerd (wrangler dev) closes an idle keep-alive socket after
// exactly 5 s without saying so in a Keep-Alive header. A call made ~5 s after the previous one can
// go out on a socket the server is closing and fail with "socket hang up (ECONNRESET)": the
// revocation steps in connection.spec.ts wait 4.9-5.1 s between calls. A loaded runner widens the
// window. Playwright offers no option to turn the pooling off, hence a context per call; each one is
// kept until the test ends so its responses stay readable. Only the request methods are provided.
export const test = base.extend({
  request: async ({ playwright, baseURL }, use) => {
    const opened: APIRequestContext[] = [];
    const call = (method: keyof APIRequestContext) => async (...args: unknown[]) => {
      const context = await playwright.request.newContext({ baseURL });
      opened.push(context);
      return (context[method] as (...a: unknown[]) => unknown).apply(context, args);
    };
    const methods = ["fetch", "get", "post", "put", "patch", "delete", "head"] as const;
    await use(Object.fromEntries(methods.map(method => [method, call(method)])) as unknown as APIRequestContext);
    await Promise.all(opened.map(context => context.dispose()));
  },
});
