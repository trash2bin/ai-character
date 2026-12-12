// Подмена сетевого слоя в тестах: маршруты по методу и пути вместо моков внутренностей.
import { vi } from 'vitest';

export type Call = { method: string; path: string; query: string; body?: string };

export type Routes = Record<string, (call: Call) => Response | Promise<Response>>;

export function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

// поток без кадров и без конца: так выглядит живая сессия, которая ещё ничего не прислала
export function openStream(): Response {
  const body = new ReadableStream<Uint8Array>({ start() {} });
  return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
}

export function installFetch(routes: Routes): Call[] {
  const calls: Call[] = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const raw = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
    const url = new URL(raw, 'http://localhost');
    const method = (init?.method ?? 'GET').toUpperCase();
    const call: Call = {
      method,
      path: url.pathname,
      query: url.search,
      body: typeof init?.body === 'string' ? init.body : undefined,
    };
    calls.push(call);
    const route = routes[`${method} ${call.path}`];
    if (!route) throw new Error(`не объявлен маршрут ${method} ${call.path}`);
    return route(call);
  });
  return calls;
}
