// Пилюля реакции под репликой персонажа: четыре эмодзи, повторный клик по выбранной снимает.
import { useState } from 'react';
import { clearReaction, setReaction } from '../../lib/api';
import { cn } from '../../lib/utils';

export const REACTIONS = [
  { id: 'love', emoji: '❤️', label: 'тепло' },
  { id: 'laugh', emoji: '😄', label: 'юмор' },
  { id: 'fire', emoji: '🔥', label: 'интерес к теме' },
  { id: 'confused', emoji: '😕', label: 'не то' },
] as const;

type Props = {
  conversationId: string;
  seq: number;
  reaction?: string | null;
};

export function ReactionPill({ conversationId, seq, reaction }: Props) {
  const [current, setCurrent] = useState<string | null>(reaction ?? null);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);

  const pick = async (id: string) => {
    if (busy) return;
    setBusy(true);
    setFailed(false);
    const remove = current === id;
    try {
      if (remove) await clearReaction(conversationId, seq);
      else await setReaction(conversationId, seq, id);
      setCurrent(remove ? null : id);
      setOpen(false);
    } catch {
      setFailed(true);
    } finally {
      setBusy(false);
    }
  };

  if (current === null && !open) {
    return (
      <button
        type="button"
        onClick={() => setOpen(true)}
        aria-label="Поставить реакцию"
        aria-expanded={false}
        className="absolute -bottom-1 left-full ml-1 flex h-6 w-6 items-center justify-center rounded-full border border-line bg-surface text-muted opacity-40 transition-opacity hover:opacity-100 focus-visible:opacity-100 group-hover:opacity-100"
      >
        <svg viewBox="0 0 24 24" className="h-3 w-3" fill="none" stroke="currentColor" strokeWidth="2.2" aria-hidden>
          <path d="M12 5v14M5 12h14" />
        </svg>
      </button>
    );
  }

  return (
    <div className="flex items-center gap-1">
      <div
        role="group"
        aria-label="Реакция на реплику"
        className="flex items-center gap-0.5 rounded-full border border-line bg-surface px-1 py-0.5"
      >
        {REACTIONS.map((item) => (
          <button
            key={item.id}
            type="button"
            onClick={() => void pick(item.id)}
            disabled={busy}
            aria-pressed={current === item.id}
            aria-label={`Реакция: ${item.label}`}
            className={cn(
              'rounded-full px-1.5 py-0.5 text-[13px] leading-none transition-opacity disabled:opacity-50',
              current === item.id ? 'bg-accent/20 opacity-100' : 'opacity-45 hover:opacity-100',
            )}
          >
            {item.emoji}
          </button>
        ))}
      </div>
      {failed && <span className="text-[11px] text-muted">не вышло</span>}
      {open && current === null && (
        <button
          type="button"
          onClick={() => setOpen(false)}
          aria-label="Убрать выбор реакции"
          className="rounded-full px-1 text-[11px] text-muted transition-colors hover:text-text"
        >
          ✕
        </button>
      )}
    </div>
  );
}
