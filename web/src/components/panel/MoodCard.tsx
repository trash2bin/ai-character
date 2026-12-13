// Настроение в панели: метка, журнал с причинами и сброс к базовой линии.
import { useCallback, useEffect, useState } from 'react';
import { ApiError, loadMood, resetMood, type MoodChange, type MoodView } from '../../lib/api';

const SOURCE_NAMES: Record<string, string> = {
  tool: 'разговор',
  event: 'событие',
  time: 'время',
  reset: 'сброс',
  admin: 'приёмка',
};

function when(at: string): string {
  const date = new Date(at);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleString('ru-RU', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });
}

function movement(change: MoodChange): string {
  const parts: string[] = [];
  const axes: Array<[keyof MoodChange['delta'], string]> = [
    ['valence', 'валентность'],
    ['energy', 'энергия'],
    ['tension', 'напряжение'],
  ];
  for (const [axis, name] of axes) {
    const value = change.delta[axis];
    if (Math.abs(value) < 0.001) continue;
    parts.push(`${name} ${value > 0 ? '+' : ''}${value.toFixed(2)}`);
  }
  return parts.join(', ');
}

export function MoodCard({ refreshKey }: { refreshKey?: number }) {
  const [view, setView] = useState<MoodView | null>(null);
  const [status, setStatus] = useState('');
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    try {
      setView(await loadMood());
      setStatus('');
    } catch {
      setStatus('Настроение не загрузилось');
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load, refreshKey]);

  const reset = async () => {
    setBusy(true);
    try {
      await resetMood();
      await load();
      setStatus('Сброшено');
      window.dispatchEvent(new Event('mood-changed'));
    } catch (error) {
      setStatus(error instanceof ApiError ? error.message : 'Сброс не прошёл');
    } finally {
      setBusy(false);
    }
  };

  if (!view) {
    return (
      <div className="rounded-[13px] border border-line bg-surface-2 p-4 text-[13px] text-muted">
        {status || 'Настроение загружается'}
      </div>
    );
  }

  const changes = view.changes;
  return (
    <div className="rounded-[13px] border border-line bg-surface-2 p-4">
      <div className="flex items-baseline justify-between gap-2">
        <p className="text-[13px] font-medium">Настроение</p>
        <button
          type="button"
          onClick={() => void reset()}
          disabled={busy}
          className="rounded-lg border border-line px-2 py-1 text-[11px] text-muted transition-colors hover:bg-surface hover:text-text disabled:opacity-50"
        >
          Сбросить
        </button>
      </div>
      <p className="mt-2 font-display text-[15px]" aria-live="polite">
        {view.label}
      </p>
      {status && <p className="mt-1 text-[11px] text-muted">{status}</p>}
      {changes.length === 0 ? (
        <p className="mt-2 text-[12px] text-muted">Пока ничего не сдвинуло настроение.</p>
      ) : (
        <ul className="mt-3 space-y-2">
          {changes.map((change, index) => (
            <li key={`${change.at}-${index}`} className="text-[12px] leading-snug">
              <span className="text-text">{change.reason}</span>
              <span className="text-muted">
                {' '}
                · {SOURCE_NAMES[change.source] ?? change.source}
                {movement(change) ? ` · ${movement(change)}` : ''} · {when(change.at)}
              </span>
              {change.source_ref && (
                <span className="block text-[11px] text-muted">событие {change.source_ref.split('@')[0].replace('life:', '')}</span>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
