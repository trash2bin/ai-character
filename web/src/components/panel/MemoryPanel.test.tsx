// Панель памяти: субъект факта, история и удаление только фактов о человеке.
import { describe, expect, it } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryPanel } from './MemoryPanel';
import { installFetch, json } from '../../test/mockFetch';

const card = { profile: {}, friends: [], topics: [], version: 1 };

const facts = {
  total: 2,
  facts: [
    {
      id: 1,
      subject_kind: 'user',
      property: 'работа',
      value: 'фельдшер на скорой',
      importance: 5,
      created_at: '2026-05-04T12:00:00Z',
      deletable: true,
    },
    {
      id: 2,
      subject_kind: 'friend',
      subject_ref: 'marina',
      property: 'работа',
      value: 'врач',
      importance: 3,
      created_at: '2026-05-04T12:00:00Z',
      deletable: false,
    },
  ],
};

describe('MemoryPanel', () => {
  it('показывает субъекта и не предлагает удалить факт о друге', async () => {
    installFetch({
      'GET /api/character': () => json(card),
      'GET /api/memory': () => json(facts),
      'GET /api/preferences': () => json({ preferences: [] }),
    });

    render(<MemoryPanel />);

    expect(await screen.findByText('фельдшер на скорой')).toBeInTheDocument();
    expect(screen.getByText('о тебе')).toBeInTheDocument();
    expect(screen.getByText('о друге')).toBeInTheDocument();
    expect(screen.getByText('фактов 2')).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: 'Удалить' })).toHaveLength(1);
  });

  it('удаляет свой факт и перечитывает список', async () => {
    let deleted = false;
    const calls = installFetch({
      'GET /api/character': () => json(card),
      'GET /api/memory': () => (deleted ? json({ facts: [], total: 0 }) : json(facts)),
      'GET /api/preferences': () => json({ preferences: [] }),
      'DELETE /api/memory/1': () => {
        deleted = true;
        return new Response(null, { status: 204 });
      },
    });

    render(<MemoryPanel />);
    await screen.findByText('фельдшер на скорой');

    await userEvent.click(screen.getByRole('button', { name: 'Удалить' }));

    await waitFor(() => expect(screen.getByText('Пока ничего. Расскажи о себе в переписке.')).toBeInTheDocument());
    expect(calls.filter((call) => call.method === 'DELETE').map((call) => call.path)).toEqual(['/api/memory/1']);
  });

  it('раскрывает историю факта', async () => {
    installFetch({
      'GET /api/character': () => json(card),
      'GET /api/memory': () => json(facts),
      'GET /api/preferences': () => json({ preferences: [] }),
      'GET /api/memory/1/history': () =>
        json({
          events: [
            { id: 1, action: 'created', actor: 'model', created_at: '2026-05-04T12:00:00Z' },
            { id: 2, action: 'superseded', actor: 'model', created_at: '2026-05-05T12:00:00Z' },
          ],
        }),
    });

    render(<MemoryPanel />);
    await screen.findByText('фельдшер на скорой');

    await userEvent.click(screen.getAllByRole('button', { name: 'История' })[0]);

    expect(await screen.findByText(/записан персонажем/)).toBeInTheDocument();
    expect(screen.getByText(/заменён персонажем/)).toBeInTheDocument();
  });
});

describe('MemoryPanel editing', () => {
  it('правит свой факт и перечитывает список', async () => {
    let fixed = false;
    const calls = installFetch({
      'GET /api/character': () => json(card),
      'GET /api/memory': () =>
        fixed
          ? json({ total: 1, facts: [{ ...facts.facts[0], value: 'врач скорой' }] })
          : json({ facts: [facts.facts[0]], total: 1 }),
      'GET /api/preferences': () => json({ preferences: [] }),
      'PUT /api/memory/1': (call) => {
        fixed = true;
        return json({ ...facts.facts[0], value: JSON.parse(call.body ?? '{}').value });
      },
    });

    render(<MemoryPanel />);
    await screen.findByText('фельдшер на скорой');

    await userEvent.click(screen.getByRole('button', { name: 'Править' }));
    const input = screen.getByLabelText('Новое значение: работа');
    await userEvent.clear(input);
    await userEvent.type(input, 'врач скорой');
    await userEvent.click(screen.getByRole('button', { name: 'Сохранить' }));

    expect(await screen.findByText('врач скорой')).toBeInTheDocument();
    expect(calls.filter((call) => call.method === 'PUT').map((call) => JSON.parse(call.body ?? '{}').value)).toEqual([
      'врач скорой',
    ]);
  });

  it('показывает предпочтения к манере отдельно и забывает все', async () => {
    let forgotten = false;
    const calls = installFetch({
      'GET /api/character': () => json(card),
      'GET /api/memory': () => json({ total: 1, facts: [facts.facts[0]] }),
      'GET /api/preferences': () =>
        forgotten
          ? json({ preferences: [] })
          : json({
              preferences: [
                {
                  id: 7,
                  subject_kind: 'user',
                  property: 'manner:краткость',
                  value: 'просил говорить короче',
                  importance: 4,
                  created_at: '2026-05-04T12:00:00Z',
                  deletable: true,
                },
              ],
            }),
      'DELETE /api/preferences': () => {
        forgotten = true;
        return new Response(null, { status: 204 });
      },
    });

    render(<MemoryPanel />);

    expect(await screen.findByText('Как с тобой говорить')).toBeInTheDocument();
    expect(screen.getByText('просил говорить короче')).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'Забыть все' }));

    await waitFor(() => expect(screen.queryByText('просил говорить короче')).not.toBeInTheDocument());
    expect(calls.some((call) => call.method === 'DELETE' && call.path === '/api/preferences')).toBe(true);
  });
});
