// Правила поведения из канона: добавление и порядок правятся здесь, промпт собирается из них.
import { useEffect, useRef, useState } from 'react';
import { ApiError, loadRules, saveRules } from '../../lib/api';

type Draft = { slug?: string; text: string; enabled: boolean };

type RowProps = {
  rule: Draft;
  index: number;
  total: number;
  onChange: (patch: Partial<Draft>) => void;
  onMove: (delta: number) => void;
  onRemove: () => void;
};

// строка правила: поле растягивается по тексту, порядок и удаление стоят под ним
function RuleRow({ rule, index, total, onChange, onMove, onRemove }: RowProps) {
  const area = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    const node = area.current;
    if (!node) return;
    node.style.height = 'auto';
    node.style.height = `${node.scrollHeight}px`;
  }, [rule.text]);

  return (
    <li className="rounded-lg border border-line bg-surface p-2">
      <div className="flex items-start gap-2">
        <input
          type="checkbox"
          checked={rule.enabled}
          onChange={(event) => onChange({ enabled: event.target.checked })}
          aria-label={`Правило ${index + 1} включено`}
          className="mt-1.5 accent-accent"
        />
        <textarea
          ref={area}
          value={rule.text}
          rows={2}
          onChange={(event) => onChange({ text: event.target.value })}
          aria-label={`Правило ${index + 1}`}
          className="min-h-[2.5rem] w-full resize-none overflow-hidden bg-transparent text-[13px] leading-relaxed text-text outline-none"
        />
      </div>
      <div className="mt-1 flex justify-end gap-1">
        <button
          type="button"
          onClick={() => onMove(-1)}
          disabled={index === 0}
          aria-label={`Поднять правило ${index + 1}`}
          className="rounded border border-line px-2 text-[11px] text-muted hover:border-accent hover:text-text disabled:opacity-40"
        >
          ↑
        </button>
        <button
          type="button"
          onClick={() => onMove(1)}
          disabled={index === total - 1}
          aria-label={`Опустить правило ${index + 1}`}
          className="rounded border border-line px-2 text-[11px] text-muted hover:border-accent hover:text-text disabled:opacity-40"
        >
          ↓
        </button>
        <button
          type="button"
          onClick={onRemove}
          aria-label={`Убрать правило ${index + 1}`}
          className="rounded border border-line px-2 text-[11px] text-muted hover:border-accent hover:text-text"
        >
          ×
        </button>
      </div>
    </li>
  );
}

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
          <RuleRow
            key={rule.slug ?? `new-${index}`}
            rule={rule}
            index={index}
            total={rules.length}
            onChange={(patch) => update(index, patch)}
            onMove={(delta) => move(index, delta)}
            onRemove={() => setRules((current) => current.filter((_, at) => at !== index))}
          />
        ))}
      </ul>
      <div className="mt-3 space-y-2">
        <span className="block text-[11px] leading-relaxed text-muted">{status}</span>
        <div className="flex justify-end gap-2">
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
