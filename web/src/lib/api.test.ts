// Разбор ответов API: реплика в очереди (202) и единый формат ошибок.
import { describe, expect, it } from 'vitest';
import { ApiError, cancelSession, sendMessage } from './api';
import { installFetch, json } from '../test/mockFetch';

const card = { profile: {}, friends: [], topics: [], version: 1 };

describe('api', () => {
  it('читает 202 как принятую в очередь реплику без сессии', async () => {
    const calls = installFetch({
      'GET /api/character': () => json(card),
      'POST /api/conversations/c-1/messages': () => json({ conversation_id: 'c-1', queued: true }, 202),
    });

    const turn = await sendMessage('c-1', 'привет');

    expect(turn).toEqual({ conversation_id: 'c-1', queued: true });
    expect(turn.session_id).toBeUndefined();
    expect(calls.filter((call) => call.method === 'POST')).toEqual([
      { method: 'POST', path: '/api/conversations/c-1/messages', query: '', body: JSON.stringify({ text: 'привет' }) },
    ]);
  });

  it('достаёт код и идентификатор запроса из тела ошибки', async () => {
    installFetch({
      'GET /api/character': () => json(card),
      'POST /api/sessions/s-1/cancel': () =>
        json({ error: { code: 'conflict', message: 'диалог занят', request_id: 'req-7', retryable: true } }, 409),
    });

    const error = await cancelSession('s-1').catch((caught: unknown) => caught);

    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 409, code: 'conflict', requestId: 'req-7', retryable: true });
    expect((error as ApiError).message).toBe('диалог занят');
  });

  it('не читает тело у 204', async () => {
    installFetch({
      'GET /api/character': () => json(card),
      'POST /api/sessions/s-1/cancel': () => new Response(null, { status: 204 }),
    });

    await expect(cancelSession('s-1')).resolves.toBeUndefined();
  });
});
