// Память в панели: что персонаж помнит о человеке, история факта и удаление своего.
import { useCallback, useEffect, useState } from 'react';
import {
  ApiError,
  deleteMemoryFact,
  fixMemoryFact,
  loadMemory,
  loadMemoryHistory,
  type MemoryEvent,
  type MemoryFact,
  type MemoryFacts,
} from '../../lib/api';

const SUBJECT_NAMES: Record<MemoryFact['subject_kind'], string> = {
  user: 'о тебе',
  character: 'о персонаже',
  friend: 'о друге',
};

const ACTION_NAMES: Record<MemoryEvent['action'], string> = {
  created: 'записан',
  superseded: 'заменён',
  deleted: 'удалён',
};

const ACTOR_NAMES: Record<MemoryEvent['actor'], string> = {
  model: 'персонажем',
  human: 'тобой',
};

function when(at: string): string {
  const date = new Date(at);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleString('ru-RU', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });
}

export function MemoryPanel() {
  const [view, setView] = useState<MemoryFacts | null>(null);
  const [status, setStatus] = useState('');
  const [busy, setBusy] = useState(false);
  const [opened, setOpened] = useState<number | null>(null);
  const [history, setHistory] = useState<MemoryEvent[]>([]);
  const [editing, setEditing] = useState<number | null>(null);
  const [draft, setDraft] = useState('');

  const load = useCallback(async () => {
    try {
      setView(await loadMemory());
      setStatus('');
    } catch (error) {
      setStatus(error instanceof ApiError ? error.message : 'Память не загрузилась');
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const remove = async (fact: MemoryFact) => {
    setBusy(true);
    try {
      await deleteMemoryFact(fact.id);
      setStatus('Удалено');
      if (opened === fact.id) setOpened(null);
      await load();
    } catch (error) {
      setStatus(error instanceof ApiError ? error.message : 'Удаление не прошло');
    } finally {
      setBusy(false);
    }
  };

  const save = async (fact: MemoryFact) => {
    setBusy(true);
    try {
      await fixMemoryFact(fact.id, draft, fact.importance);
      setEditing(null);
      setStatus('Исправлено');
      await load();
    } catch (error) {
      setStatus(error instanceof ApiError ? error.message : 'Правка не прошла');
    } finally {
      setBusy(false);
    }
  };

  const toggle = async (fact: MemoryFact) => {
    if (opened === fact.id) {
      setOpened(null);
      return;
    }
    setOpened(fact.id);
    setHistory([]);
    try {
      const answer = await loadMemoryHistory(fact.id);
      setHistory(answer.events);
    } catch {
      setStatus('История не загрузилась');
    }
  };

  if (!view) {
    return (
      <div className="rounded-[13px] border border-line bg-surface-2 p-4 text-[13px] text-muted">
        <p>{status || 'Память загружается'}</p>
        {status && (
          <button
            type="button"
            onClick={() => void load()}
            className="mt-2 rounded-lg border border-line px-2 py-1 text-[11px] transition-colors hover:bg-surface hover:text-text"
          >
            Повторить
          </button>
        )}
      </div>
    );
  }

  return (
    <div className="rounded-[13px] border border-line bg-surface-2 p-4">
      <div className="flex items-baseline justify-between gap-2">
        <p className="text-[13px] font-medium">Что персонаж помнит</p>
        <span className="text-[11px] text-muted">фактов {view.total}</span>
      </div>
      {status && <p className="mt-1 text-[11px] text-muted">{status}</p>}
      {view.facts.length === 0 ? (
        <p className="mt-2 text-[12px] text-muted">Пока ничего. Расскажи о себе в переписке.</p>
      ) : (
        <ul className="mt-3 space-y-3">
          {view.facts.map((fact) => (
            <li key={fact.id} className="border-t border-line pt-3 first:border-0 first:pt-0">
              <div className="flex items-center justify-between gap-2">
                <p className="text-[11px] uppercase tracking-wide text-muted">{SUBJECT_NAMES[fact.subject_kind]}</p>
                <div className="flex shrink-0 gap-1">
                  {fact.deletable && (
                    <button
                      type="button"
                      onClick={() => {
                        setEditing(editing === fact.id ? null : fact.id);
                        setDraft(fact.value);
                      }}
                      className="rounded-lg border border-line px-2 py-1 text-[11px] text-muted transition-colors hover:bg-surface hover:text-text"
                    >
                      Править
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => void toggle(fact)}
                    aria-expanded={opened === fact.id}
                    className="rounded-lg border border-line px-2 py-1 text-[11px] text-muted transition-colors hover:bg-surface hover:text-text"
                  >
                    История
                  </button>
                  {fact.deletable && (
                    <button
                      type="button"
                      onClick={() => void remove(fact)}
                      disabled={busy}
                      className="rounded-lg border border-line px-2 py-1 text-[11px] text-muted transition-colors hover:bg-surface hover:text-text disabled:opacity-50"
                    >
                      Удалить
                    </button>
                  )}
                </div>
              </div>
              <p className="mt-1 break-words text-[13px] leading-snug">
                <span className="text-muted">{fact.property}: </span>
                {fact.value}
              </p>
              {editing === fact.id && (
                <div className="mt-2 flex gap-1">
                  <input
                    value={draft}
                    onChange={(event) => setDraft(event.target.value)}
                    aria-label={`Новое значение: ${fact.property}`}
                    className="min-w-0 flex-1 rounded-lg border border-line bg-surface px-2 py-1 text-[12px]"
                  />
                  <button
                    type="button"
                    onClick={() => void save(fact)}
                    disabled={busy || draft.trim() === ''}
                    className="rounded-lg border border-line px-2 py-1 text-[11px] text-muted transition-colors hover:bg-surface hover:text-text disabled:opacity-50"
                  >
                    Сохранить
                  </button>
                </div>
              )}
              {opened === fact.id && (
                <ul className="mt-2 space-y-1 text-[11px] text-muted">
                  {history.length === 0 ? (
                    <li>История пуста</li>
                  ) : (
                    history.map((event) => (
                      <li key={event.id}>
                        {ACTION_NAMES[event.action] ?? event.action} {ACTOR_NAMES[event.actor] ?? event.actor} ·{' '}
                        {when(event.created_at)}
                      </li>
                    ))
                  )}
                </ul>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
