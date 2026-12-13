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

type Scripted = { response: Response; push: (frame: string) => void; close: () => void };

// поток, в который тест подкладывает кадры и обрывает его: так видно догон после обрыва
export function scriptedStream(): Scripted {
  let controller: ReadableStreamDefaultController<Uint8Array> | null = null;
  const encoder = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(inner) {
      controller = inner;
    },
  });
  return {
    response: new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } }),
    push: (frame) => controller?.enqueue(encoder.encode(frame)),
    close: () => controller?.close(),
  };
}

// кадр SSE: номер нужен клиенту для догона, event отличает reset от обычного события
export function eventFrame(id: string, payload: Record<string, unknown>, event = 'message'): string {
  return `id: ${id}\nevent: ${event}\ndata: ${JSON.stringify(payload)}\n\n`;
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
