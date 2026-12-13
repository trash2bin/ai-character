// Сжатие контекста в приёмке: объём контекста, ручной запуск, откат сводки и журнал прогонов.
import { plural } from '../../lib/plural';
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  ApiError,
  loadCompaction,
  rollbackCompaction,
  startCompaction,
  type CompactionJournal,
  type CompactionRun,
} from '../../lib/api';

const TRIGGERS: Record<string, string> = {
  hard: 'жёсткий порог',
  soft: 'мягкий порог',
  manual: 'вручную',
};

function when(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleString('ru-RU', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });
}

function volume(run: CompactionRun): string {
  if (run.before_tokens === 0) return '';
  const after = run.after_tokens > 0 ? run.after_tokens : '?';
  return `${run.before_tokens} → ${after} токенов`;
}

export function CompactionPanel({ conversationId }: { conversationId: string }) {
  const [journal, setJournal] = useState<CompactionJournal | null>(null);
  const [message, setMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const [closed, setClosed] = useState(false);
  const polling = useRef<number | null>(null);

  const load = useCallback(async () => {
    if (!conversationId) return;
    try {
      setJournal(await loadCompaction(conversationId));
      setClosed(false);
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) {
        setClosed(true);
        setMessage('Недоступно: сервер запущен без ADMIN_MODE');
        return;
      }
      setMessage(error instanceof ApiError ? error.message : 'Не получилось');
    }
  }, [conversationId]);

  useEffect(() => {
    void load();
    return () => {
      if (polling.current !== null) window.clearTimeout(polling.current);
    };
  }, [load]);

  // прогон идёт в фоне: журнал обновляется, пока не появится результат
  const poll = useCallback(() => {
    polling.current = window.setTimeout(async () => {
      await load();
      polling.current = null;
    }, 2000);
  }, [load]);

  const compact = async () => {
    setBusy(true);
    setMessage('Запускаю…');
    try {
      const answer = await startCompaction(conversationId);
      setMessage(answer.started ? 'Сжимаю в фоне' : (answer.reason ?? 'Сжимать нечего'));
      if (answer.started) poll();
      await load();
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : 'Не получилось');
    } finally {
      setBusy(false);
    }
  };

  const rollback = async () => {
    setBusy(true);
    try {
      const answer = await rollbackCompaction(conversationId);
      setMessage(`Активна сводка до реплики ${answer.covers_until_seq}`);
      await load();
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : 'Не получилось');
    } finally {
      setBusy(false);
    }
  };

  if (!conversationId) {
    return (
      <div className="mt-4 rounded-[13px] border border-line bg-surface-2 p-4">
        <p className="text-[13px] font-medium">Сжатие</p>
        <p className="mt-1 text-[12px] text-muted">Начните разговор: сжимать пока нечего.</p>
      </div>
    );
  }

  const state = journal?.state;

  return (
    <div className="mt-4 rounded-[13px] border border-line bg-surface-2 p-4">
      <div className="flex items-center justify-between gap-2">
        <p className="text-[13px] font-medium">Сжатие</p>
        <div className="flex gap-2">
          <button
            type="button"
            onClick={() => void rollback()}
            disabled={busy || closed}
            className="rounded-lg border border-line px-3 py-1.5 text-[12px] transition-colors hover:border-accent disabled:opacity-60"
          >
            Откатить сводку
          </button>
          <button
            type="button"
            onClick={() => void compact()}
            disabled={busy || closed}
            className="rounded-lg border border-line px-3 py-1.5 text-[12px] transition-colors hover:border-accent disabled:opacity-60"
          >
            Сжать контекст
          </button>
        </div>
      </div>
      <p className="mt-1 text-[12px] leading-relaxed text-muted">
        Ручной запуск не ждёт порогов: он сжимает на любом объёме, если отрезок больше удвоенного хвоста.
      </p>
      {state && (
        <dl className="mt-2 grid grid-cols-2 gap-x-3 gap-y-1 text-[11px] text-muted">
          <div>
            <dt className="inline">В контексте: </dt>
            <dd className="inline text-text">
              {state.estimate} {plural(state.estimate, 'токен', 'токена', 'токенов')}
            </dd>
          </div>
          <div>
            <dt className="inline">Непокрытых реплик: </dt>
            <dd className="inline text-text">
              {state.uncovered} на {state.uncovered_tokens}{' '}
              {plural(state.uncovered_tokens, 'токен', 'токена', 'токенов')}
            </dd>
          </div>
          <div>
            <dt className="inline">Хвост: </dt>
            <dd className="inline text-text">
              {state.tail_messages} {plural(state.tail_messages, 'реплика', 'реплики', 'реплик')},{' '}
              {state.tail_budget_tokens} {plural(state.tail_budget_tokens, 'токен', 'токена', 'токенов')}
            </dd>
          </div>
          <div>
            <dt className="inline">Сводка: </dt>
            <dd className="inline text-text">
              {state.has_summary ? `до реплики ${state.covers_until_seq}` : 'нет'}
            </dd>
          </div>
        </dl>
      )}
      {message && <p className="mt-2 text-[11px] text-muted">{message}</p>}
      {journal && journal.runs.length > 0 && (
        <ul className="mt-3 space-y-2">
          {journal.runs.map((run) => (
            <li key={run.id} className="rounded-lg border border-line px-3 py-2 text-[11px]">
              <div className="flex items-center justify-between gap-2">
                <span className="text-text">{TRIGGERS[run.trigger] ?? run.trigger}</span>
                <span className="text-muted">{when(run.at)}</span>
              </div>
              <div className="mt-1 text-muted">
                {volume(run)}
                {run.cost_usd > 0 && ` · $${run.cost_usd.toFixed(3)}`}
              </div>
              {run.error && <div className="mt-1 text-red-400">{run.error}</div>}
            </li>
          ))}
        </ul>
      )}
      {journal && journal.runs.length === 0 && !closed && (
        <p className="mt-3 text-[11px] text-muted">Прогонов ещё не было.</p>
      )}
    </div>
  );
}
