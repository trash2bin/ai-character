// Чтение потока событий сессии: разбор кадров SSE, восстановление с последнего номера.
import type { AgentEvent } from './api';

export type Frame = { id?: string; event: string; data: string };

export type StreamHandlers = {
  onFrame: (frame: Frame) => void;
  onError: (error: Error) => void;
  onFatal: (error: StreamError) => void;
  onClose: () => void;
};

export class StreamError extends Error {
  constructor(readonly status: number) {
    super(`поток недоступен: ${status}`);
  }
}

const retryDelays = [400, 800, 1600, 3200, 5000];
const fatalStatuses = new Set([400, 401, 403, 404]);

export class SessionStream {
  private controller: AbortController | null = null;
  private attempt = 0;
  private stopped = false;
  private lastId: string | undefined;
  private heard = false;

  constructor(
    private readonly sessionId: string,
    private readonly handlers: StreamHandlers,
    after?: string,
  ) {
    this.lastId = after;
  }

  get lastEventId(): string | undefined {
    return this.lastId;
  }

  get receivedAnything(): boolean {
    return this.heard;
  }

  start(): void {
    this.stopped = false;
    void this.open();
  }

  stop(): void {
    this.stopped = true;
    this.controller?.abort();
    this.controller = null;
  }

  private async open(): Promise<void> {
    this.controller = new AbortController();
    try {
      const headers: Record<string, string> = { Accept: 'text/event-stream' };
      if (this.lastId) headers['Last-Event-ID'] = this.lastId;
      const response = await fetch(`/api/sessions/${this.sessionId}/events`, {
        headers,
        credentials: 'same-origin',
        signal: this.controller.signal,
      });
      if (!response.ok) throw new StreamError(response.status);
      if (!response.body) throw new StreamError(502);
      await this.read(response.body);
      if (!this.stopped) this.handlers.onClose();
    } catch (error) {
      if (this.stopped || (error instanceof DOMException && error.name === 'AbortError')) return;
      if (error instanceof StreamError && fatalStatuses.has(error.status)) {
        this.handlers.onFatal(error);
        return;
      }
      this.attempt += 1;
      if (this.attempt > retryDelays.length) {
        this.handlers.onError(error instanceof Error ? error : new Error('поток прерван'));
        return;
      }
      await new Promise((resolve) => setTimeout(resolve, retryDelays[this.attempt - 1]));
      if (!this.stopped) void this.open();
    }
  }

  private async read(body: ReadableStream<Uint8Array>): Promise<void> {
    const reader = body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) return;
        buffer += decoder.decode(value, { stream: true });
        let boundary = buffer.indexOf('\n\n');
        while (boundary >= 0) {
          const frame = parseFrame(buffer.slice(0, boundary));
          buffer = buffer.slice(boundary + 2);
          if (frame) {
            // пауза сбрасывается только по живому кадру: иначе «200 и сразу обрыв» крутится вечно
            this.attempt = 0;
            this.heard = true;
            if (frame.id) this.lastId = frame.id;
            this.handlers.onFrame(frame);
          }
          boundary = buffer.indexOf('\n\n');
        }
      }
    } finally {
      reader.releaseLock();
    }
  }
}

export function parseFrame(raw: string): Frame | null {
  const frame: Frame = { event: 'message', data: '' };
  for (const line of raw.split('\n')) {
    if (!line || line.startsWith(':')) continue;
    const colon = line.indexOf(':');
    const field = colon < 0 ? line : line.slice(0, colon);
    const value = colon < 0 ? '' : line.slice(colon + 1).replace(/^ /, '');
    if (field === 'id') frame.id = value;
    if (field === 'event') frame.event = value;
    if (field === 'data') frame.data = frame.data ? `${frame.data}\n${value}` : value;
  }
  return frame.data ? frame : null;
}

export function decodeEvent(frame: Frame): AgentEvent | null {
  if (frame.event === 'reset') return { session_id: '', kind: 'reset' };
  try {
    const parsed = JSON.parse(frame.data) as AgentEvent;
    return parsed.kind ? parsed : null;
  } catch {
    return null;
  }
}
