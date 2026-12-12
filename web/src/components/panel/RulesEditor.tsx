// Правила поведения из канона: добавление и порядок правятся здесь, промпт собирается из них.
import { useEffect, useState } from 'react';
import { ApiError, loadRules, saveRules } from '../../lib/api';

type Draft = { slug?: string; text: string; enabled: boolean };

export function RulesEditor() {
  const [rules, setRules] = useState<Draft[]>([]);
  const [status, setStatus] = useState('');

  useEffect(() => {
    let cancelled = false;
    void loadRules()
      .then(({ rules }) => {
        if (!cancelled) setRules(rules.map(({ slug, text, enabled }) => ({ slug, text, enabled })));
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, []);

  const update = (index: number, patch: Partial<Draft>) => {
    setRules((current) => current.map((rule, at) => (at === index ? { ...rule, ...patch } : rule)));
  };

  const move = (index: number, delta: number) => {
    setRules((current) => {
      const target = index + delta;
      if (target < 0 || target >= current.length) return current;
      const next = [...current];
      [next[index], next[target]] = [next[target], next[index]];
      return next;
    });
  };

  const save = async () => {
    setStatus('Сохраняю…');
    try {
      const { version } = await saveRules(rules.filter((rule) => rule.text.trim() !== ''));
      setStatus(`Сохранено, версия канона ${version}`);
    } catch (error) {
      const api = error instanceof ApiError ? error : null;
      setStatus(api?.status === 404 ? 'Правка недоступна: сервер запущен без ADMIN_MODE' : 'Не сохранилось');
    }
  };

  return (
    <div className="mt-4 rounded-[13px] border border-line bg-surface-2 p-4">
      <p className="text-[13px] font-medium">Правила поведения</p>
      <p className="mt-1 text-[12px] leading-relaxed text-muted">
        Читаются моделью последними, в этом же порядке. Отключённое правило остаётся в списке, но в промпт не идёт.
      </p>
      <ul className="mt-3 space-y-2">
        {rules.map((rule, index) => (
          <li key={rule.slug ?? `new-${index}`} className="flex items-start gap-2">
            <input
              type="checkbox"
              checked={rule.enabled}
              onChange={(event) => update(index, { enabled: event.target.checked })}
              aria-label={`Правило ${index + 1} включено`}
              className="mt-2 accent-accent"
            />
            <textarea
              value={rule.text}
              onChange={(event) => update(index, { text: event.target.value })}
              rows={2}
              aria-label={`Правило ${index + 1}`}
              className="w-full resize-none rounded-lg border border-line bg-surface px-3 py-2 text-[13px] leading-relaxed text-text outline-none focus:border-accent"
            />
            <div className="flex flex-col gap-1">
              <button
                type="button"
                onClick={() => move(index, -1)}
                aria-label={`Поднять правило ${index + 1}`}
                className="rounded border border-line px-1.5 text-[11px] text-muted hover:border-accent hover:text-text"
              >
                ↑
              </button>
              <button
                type="button"
                onClick={() => move(index, 1)}
                aria-label={`Опустить правило ${index + 1}`}
                className="rounded border border-line px-1.5 text-[11px] text-muted hover:border-accent hover:text-text"
              >
                ↓
              </button>
              <button
                type="button"
                onClick={() => setRules((current) => current.filter((_, at) => at !== index))}
                aria-label={`Убрать правило ${index + 1}`}
                className="rounded border border-line px-1.5 text-[11px] text-muted hover:border-accent hover:text-text"
              >
                ×
              </button>
            </div>
          </li>
        ))}
      </ul>
      <div className="mt-3 flex items-center justify-between gap-2">
        <span className="text-[11px] text-muted">{status}</span>
        <div className="flex gap-2">
          <button
            type="button"
            onClick={() => setRules((current) => [...current, { text: '', enabled: true }])}
            className="rounded-lg border border-line px-3 py-1.5 text-[13px] text-text transition-colors hover:border-accent"
          >
            Добавить
          </button>
          <button
            type="button"
            onClick={() => void save()}
            className="rounded-lg bg-accent px-3 py-1.5 text-[13px] font-medium text-surface transition-opacity hover:opacity-90"
          >
            Сохранить
          </button>
        </div>
      </div>
    </div>
  );
}
