// Ручная правка осей в приёмке: причина «приёмка» пишется в тот же журнал, что и у модели.
import { useState } from 'react';
import { adminMood, adminResetMood, ApiError } from '../../lib/api';

const AXES = [
  { key: 'valence', label: 'валентность', hint: 'насколько хорошо' },
  { key: 'energy', label: 'энергия', hint: 'насколько бодро' },
  { key: 'tension', label: 'напряжение', hint: 'насколько натянуто' },
] as const;

type Axis = (typeof AXES)[number]['key'];

export function MoodEditor({ onChanged }: { onChanged?: () => void }) {
  const [delta, setDelta] = useState<Record<Axis, number>>({ valence: 0.1, energy: 0, tension: 0 });
  const [status, setStatus] = useState('');
  const [busy, setBusy] = useState(false);

  const send = async (action: () => Promise<{ label: string }>, done: string) => {
    setBusy(true);
    try {
      const answer = await action();
      setStatus(`${done}: ${answer.label}`);
      onChanged?.();
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) {
        setStatus('Недоступно: сервер запущен без ADMIN_MODE');
      } else if (error instanceof ApiError && error.status === 422) {
        setStatus('Сдвинь хотя бы одну ось');
      } else {
        setStatus('Не получилось');
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="mt-4 rounded-[13px] border border-line bg-surface-2 p-4">
      <p className="text-[13px] font-medium">Настроение</p>
      <p className="mt-1 text-[11px] leading-snug text-muted">
        Сдвиг осей с причиной «приёмка». Журнал тот же, что у модели и событий.
      </p>
      <div className="mt-3 space-y-2">
        {AXES.map((axis) => (
          <label key={axis.key} className="flex min-w-0 items-center gap-2 text-[12px]">
            <span className="w-24 shrink-0">{axis.label}</span>
            <input
              type="range"
              min={-0.5}
              max={0.5}
              step={0.05}
              value={delta[axis.key]}
              onChange={(event) => setDelta((current) => ({ ...current, [axis.key]: Number(event.target.value) }))}
              className="min-w-0 flex-1 accent-accent"
              aria-label={axis.label}
            />
            <span className="w-10 text-right tabular-nums text-muted">{delta[axis.key].toFixed(2)}</span>
          </label>
        ))}
      </div>
      <div className="mt-3 flex items-center gap-2">
        <button
          type="button"
          disabled={busy}
          onClick={() => void send(() => adminMood(delta), 'Сдвинуто')}
          className="rounded-lg bg-accent px-3 py-1.5 text-[12px] font-medium text-bg disabled:opacity-50"
        >
          Сдвинуть
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => void send(() => adminResetMood(), 'Сброшено')}
          className="rounded-lg border border-line px-3 py-1.5 text-[12px] text-muted transition-colors hover:bg-surface hover:text-text disabled:opacity-50"
        >
          К базовой линии
        </button>
        {status && <span className="text-[11px] text-muted">{status}</span>}
      </div>
    </div>
  );
}
