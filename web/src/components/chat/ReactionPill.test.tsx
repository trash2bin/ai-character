// Пилюля реакции: выбор эмодзи ставит реакцию, повторный клик по той же снимает её.
import { describe, expect, it } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ReactionPill } from './ReactionPill';
import { installFetch, json } from '../../test/mockFetch';

const card = { profile: {}, friends: [], topics: [], version: 1 };
const path = '/api/conversations/c-1/messages/3/reaction';

describe('ReactionPill', () => {
  it('не занимает места, пока реакций нет: видна только кнопка выбора', () => {
    installFetch({ 'GET /api/character': () => json(card) });

    render(<ReactionPill conversationId="c-1" seq={3} />);

    expect(screen.getByRole('button', { name: 'Поставить реакцию' })).toBeInTheDocument();
    expect(screen.queryByRole('group', { name: 'Реакция на реплику' })).not.toBeInTheDocument();
  });

  it('ставит реакцию и снимает её вторым кликом по той же эмодзи', async () => {
    const calls = installFetch({
      'GET /api/character': () => json(card),
      [`PUT ${path}`]: () => new Response(null, { status: 204 }),
      [`DELETE ${path}`]: () => new Response(null, { status: 204 }),
    });

    render(<ReactionPill conversationId="c-1" seq={3} />);

    await userEvent.click(screen.getByRole('button', { name: 'Поставить реакцию' }));
    await userEvent.click(screen.getByRole('button', { name: 'Реакция: тепло' }));

    await waitFor(() => expect(screen.getByRole('button', { name: 'Реакция: тепло' })).toHaveAttribute('aria-pressed', 'true'));

    await userEvent.click(screen.getByRole('button', { name: 'Реакция: тепло' }));

    const toPill = () => calls.filter((call) => call.path === path);
    await waitFor(() => expect(toPill().map((call) => call.method)).toEqual(['PUT', 'DELETE']));
    expect(toPill()[0].body).toBe(JSON.stringify({ reaction: 'love' }));
    expect(screen.queryByRole('button', { name: 'Реакция: тепло' })).not.toBeInTheDocument();
  });

  it('заменяет реакцию другой без снятия', async () => {
    const calls = installFetch({
      'GET /api/character': () => json(card),
      [`PUT ${path}`]: () => new Response(null, { status: 204 }),
    });

    render(<ReactionPill conversationId="c-1" seq={3} reaction="love" />);

    await userEvent.click(screen.getByRole('button', { name: 'Реакция: интерес к теме' }));

    await waitFor(() => expect(screen.getByRole('button', { name: 'Реакция: интерес к теме' })).toHaveAttribute('aria-pressed', 'true'));
    const toPill = calls.filter((call) => call.path === path);
    expect(toPill.map((call) => call.method)).toEqual(['PUT']);
    expect(toPill[0].body).toBe(JSON.stringify({ reaction: 'fire' }));
  });

  it('оставляет выбор открытым, если запрос не прошёл', async () => {
    installFetch({
      'GET /api/character': () => json(card),
      [`PUT ${path}`]: () => json({ error: { code: 'conflict', message: 'нельзя', request_id: 'r', retryable: true } }, 409),
    });

    render(<ReactionPill conversationId="c-1" seq={3} reaction="love" />);

    await userEvent.click(screen.getByRole('button', { name: 'Реакция: юмор' }));

    expect(await screen.findByText('не вышло')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Реакция: тепло' })).toHaveAttribute('aria-pressed', 'true');
  });
});
