// Хук переписки: очередь при занятом диалоге, восстановление после перезагрузки и порядок реплик.
import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Message, Page, State } from '../lib/api';
import { installFetch, json, openStream } from '../test/mockFetch';
import { useConversation } from './useConversation';

const conversationId = 'c-test';

function fromNina(seq: number, text: string): Message {
  return { seq, role: 'assistant', text };
}

function fromUser(seq: number, text: string): Message {
  return { seq, role: 'user', text };
}

function page(messages: Message[], queued: string[] = []): Page {
  return { conversation_id: conversationId, messages, queued };
}

function state(overrides: Partial<State> = {}): State {
  return { conversation_id: conversationId, session_id: '', status: 'idle', busy: false, queued: 0, ...overrides };
}

// хук отвечает на промисах, а не на таймерах: состояние двигаем прогоном микрозадач
async function until(check: () => void, ticks = 200): Promise<void> {
  let failure: unknown;
  for (let i = 0; i < ticks; i += 1) {
    try {
      check();
      return;
    } catch (error) {
      failure = error;
    }
    await act(async () => {
      await Promise.resolve();
    });
  }
  throw failure;
}

// опрос занятости живёт на интервале: его двигаем руками, чтобы не ждать секунды
async function tick(ms = 3000): Promise<void> {
  await act(async () => {
    vi.advanceTimersByTime(ms);
  });
}

function texts(messages: Message[]): string[] {
  return messages.map((message) => message.text);
}

beforeEach(() => {
  localStorage.clear();
  localStorage.setItem('nina.conversation', conversationId);
  vi.useFakeTimers({ toFake: ['setInterval'] });
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('useConversation', () => {
  it('ставит реплику в очередь, пока диалог занят', async () => {
    let current = page([fromNina(1, 'привет, я Нина')]);
    const currentState = state({ busy: true });
    // ответ сервера придерживается: так видно, что реплика не ждёт подтверждения
    let accept: () => void = () => undefined;
    const accepted = new Promise<void>((resolve) => {
      accept = resolve;
    });
    const calls = installFetch({
      'GET /api/character': () => json({}),
      'GET /api/conversations/c-test': () => json(currentState),
      'GET /api/conversations/c-test/messages': () => json(current),
      'POST /api/conversations/c-test/messages': async () => {
        await accepted;
        current = page([fromNina(1, 'привет, я Нина')], ['вторая реплика']);
        return json({ conversation_id: conversationId, queued: true }, 202);
      },
    });

    const { result } = renderHook(() => useConversation());
    await until(() => expect(result.current.phase).toBe('busy'));

    let sent = Promise.resolve();
    await act(async () => {
      sent = result.current.send('вторая реплика');
    });
    expect(texts(result.current.messages)).toEqual(['привет, я Нина', 'вторая реплика']);

    accept();
    await act(async () => {
      await sent;
    });

    expect(texts(result.current.messages)).toEqual(['привет, я Нина', 'вторая реплика']);
    expect(result.current.phase).toBe('busy');
    expect(calls.filter((call) => call.method === 'POST')).toHaveLength(1);
  });

  it('восстанавливает очередь из страницы после перезагрузки', async () => {
    installFetch({
      'GET /api/character': () => json({}),
      'GET /api/conversations/c-test': () => json(state({ busy: true, queued: 1 })),
      'GET /api/conversations/c-test/messages': () => json(page([fromNina(1, 'привет')], ['ждёт ответа'])),
    });

    const { result } = renderHook(() => useConversation());
    await until(() => expect(result.current.phase).toBe('busy'));

    expect(texts(result.current.messages)).toEqual(['привет', 'ждёт ответа']);
    expect(result.current.messages.at(-1)?.role).toBe('user');
  });

  it('не переподключается к уже идущей сессии', async () => {
    const calls = installFetch({
      'GET /api/character': () => json({}),
      'GET /api/conversations/c-test': () => json(state({ status: 'running', session_id: 's-1', busy: true })),
      'GET /api/conversations/c-test/messages': () => json(page([fromUser(1, 'вопрос')])),
      'GET /api/sessions/s-1/events': () => openStream(),
    });

    const { result } = renderHook(() => useConversation());
    await until(() => expect(result.current.phase).toBe('waiting'));

    await tick();
    await until(() => expect(calls.filter((call) => call.path === '/api/conversations/c-test').length).toBeGreaterThan(1));
    await tick();
    await until(() => expect(calls.filter((call) => call.path === '/api/conversations/c-test').length).toBeGreaterThan(2));

    expect(calls.filter((call) => call.path === '/api/sessions/s-1/events')).toHaveLength(1);
    expect(result.current.phase).toBe('waiting');
  });

  it('ставит ждущую реплику после ответа и не дублирует её', async () => {
    let currentState = state({ busy: true, queued: 1 });
    let current = page([fromUser(1, 'первый вопрос')], ['вторая реплика']);
    installFetch({
      'GET /api/character': () => json({}),
      'GET /api/conversations/c-test': () => json(currentState),
      'GET /api/conversations/c-test/messages': () => json(current),
    });

    const { result } = renderHook(() => useConversation());
    await until(() => expect(result.current.phase).toBe('busy'));
    expect(texts(result.current.messages)).toEqual(['первый вопрос', 'вторая реплика']);

    currentState = state();
    current = page([fromUser(1, 'первый вопрос'), fromNina(2, 'ответ'), fromUser(3, 'вторая реплика')]);
    await tick();

    await until(() => expect(result.current.phase).toBe('idle'));
    expect(texts(result.current.messages)).toEqual(['первый вопрос', 'ответ', 'вторая реплика']);
  });
});
