// Блок жизни админки: проживание часов сдвигает время персонажа и обновляет переписку.
import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { LifeEditor } from './LifeEditor';
import { installFetch, json } from '../../test/mockFetch';

const card = { profile: {}, friends: [], topics: [], version: 1 };
const catalog = { arcs: [], events: [] };

describe('LifeEditor', () => {
  it('проживает часы жизни, показывает итог и обновляет переписку', async () => {
    const calls = installFetch({
      'GET /api/character': () => json(card),
      'GET /api/admin/life': () => json(catalog),
      'POST /api/admin/life/advance': () => json({ slots: 12, published: 3, collapsed: 1, first_run: false }),
    });
    const refresh = vi.fn().mockResolvedValue(undefined);

    render(<LifeEditor conversationId="c-1" onRefreshConversation={refresh} />);
    await screen.findByText('Жизнь персонажа');

    expect(screen.getByLabelText('часы жизни')).toHaveValue(12);
    await userEvent.click(screen.getByRole('button', { name: 'Прожить' }));

    await waitFor(() => expect(calls.filter((call) => call.method === 'POST')).toHaveLength(1));
    expect(calls.find((call) => call.method === 'POST')).toMatchObject({
      path: '/api/admin/life/advance',
      body: JSON.stringify({ conversation_id: 'c-1', hours: 12 }),
    });

    expect(await screen.findByText(/Прожито слотов: 12/)).toBeInTheDocument();
    expect(screen.getByText(/опубликовано событий: 3/)).toBeInTheDocument();
    expect(screen.getByText(/схлопнуто: 1/)).toBeInTheDocument();
    expect(refresh).toHaveBeenCalled();
  });

  it('проживает столько часов, сколько ввели', async () => {
    const calls = installFetch({
      'GET /api/character': () => json(card),
      'GET /api/admin/life': () => json(catalog),
      'POST /api/admin/life/advance': () => json({ slots: 48, published: 0, collapsed: 0, first_run: false }),
    });

    render(<LifeEditor conversationId="c-1" />);
    await screen.findByText('Жизнь персонажа');

    const hours = screen.getByLabelText('часы жизни');
    await userEvent.clear(hours);
    await userEvent.type(hours, '48');
    await userEvent.click(screen.getByRole('button', { name: 'Прожить' }));

    await waitFor(() => expect(calls.filter((call) => call.method === 'POST')).toHaveLength(1));
    expect(calls.find((call) => call.method === 'POST')?.body).toBe(
      JSON.stringify({ conversation_id: 'c-1', hours: 48 }),
    );
  });

  it('не отправляет пустые часы и часы вне 1..168', async () => {
    const calls = installFetch({
      'GET /api/character': () => json(card),
      'GET /api/admin/life': () => json(catalog),
    });

    render(<LifeEditor conversationId="c-1" />);
    await screen.findByText('Жизнь персонажа');

    const hours = screen.getByLabelText('часы жизни');
    await userEvent.clear(hours);
    await userEvent.click(screen.getByRole('button', { name: 'Прожить' }));
    expect(await screen.findByText('Часы: целое число от 1 до 168')).toBeInTheDocument();

    await userEvent.type(hours, '200');
    await userEvent.click(screen.getByRole('button', { name: 'Прожить' }));

    expect(calls.filter((call) => call.method === 'POST')).toHaveLength(0);
  });
});
