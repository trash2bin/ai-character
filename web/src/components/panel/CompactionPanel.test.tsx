// Блок сжатия в приёмке: цифры контекста, причина отказа и журнал прогонов.
import { describe, expect, it } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { CompactionPanel } from './CompactionPanel';
import { installFetch, json } from '../../test/mockFetch';

const state = {
  estimate: 3820,
  uncovered: 42,
  uncovered_tokens: 900,
  has_summary: true,
  covers_until_seq: 27,
  tail_messages: 4,
  tail_budget_tokens: 1200,
  soft_tokens: 6000,
  hard_tokens: 8000,
  running: false,
};

const journal = {
  state,
  runs: [
    {
      id: 4,
      trigger: 'manual',
      before_tokens: 3820,
      after_tokens: 2650,
      summary_id: 4,
      model: 'background',
      cost_usd: 0.004,
      at: '2026-03-06T09:00:00Z',
    },
  ],
};

describe('CompactionPanel', () => {
  it('показывает объём контекста, границу сводки и прогоны', async () => {
    installFetch({ 'GET /api/admin/compaction': () => json(journal) });

    render(<CompactionPanel conversationId="c-1" />);

    expect(await screen.findByText('3820 токенов')).toBeInTheDocument();
    expect(screen.getByText(/42 на 900 токенов/)).toBeInTheDocument();
    expect(screen.getByText('до реплики 27')).toBeInTheDocument();
    expect(screen.getByText('вручную')).toBeInTheDocument();
    expect(screen.getByText(/3820 → 2650 токенов/)).toBeInTheDocument();
  });

  it('объясняет отказ «сжимать нечего» вместо ошибки', async () => {
    installFetch({
      'GET /api/admin/compaction': () => json({ state: { ...state, uncovered: 3 }, runs: [] }),
      'POST /api/admin/compaction': () =>
        json({ started: false, reason: 'сжимать нечего: 3 непокрытых реплик на 90 токенов при хвосте 4 реплик и 1200 токенов', state }),
    });

    render(<CompactionPanel conversationId="c-1" />);
    await screen.findByText('3820 токенов');

    await userEvent.click(screen.getByRole('button', { name: 'Сжать контекст' }));

    await waitFor(() =>
      expect(screen.getByText('сжимать нечего: 3 непокрытых реплик на 90 токенов при хвосте 4 реплик и 1200 токенов')).toBeInTheDocument(),
    );
    expect(screen.getByText('Прогонов ещё не было.')).toBeInTheDocument();
  });

  it('показывает, что откатывать некуда', async () => {
    installFetch({
      'GET /api/admin/compaction': () => json({ state, runs: [] }),
      'POST /api/admin/compaction/rollback': () =>
        json({ error: { code: 'validation', message: 'откатывать некуда: активная сводка одна' } }, 400),
    });

    render(<CompactionPanel conversationId="c-1" />);
    await screen.findByText('3820 токенов');

    await userEvent.click(screen.getByRole('button', { name: 'Откатить сводку' }));

    await waitFor(() =>
      expect(screen.getByText('откатывать некуда: активная сводка одна')).toBeInTheDocument(),
    );
  });
});
