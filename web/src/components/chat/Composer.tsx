import { useEffect, useRef, useState } from 'react';
import { Button } from '../ui/button';
import type { Phase } from '../../hooks/useConversation';

type Props = {
  draft: string;
  onDraft: (value: string) => void;
  onSend: (text: string) => void;
  onCancel: () => void;
  phase: Phase;
  busy: boolean;
};

// подсказка объясняет задержку, но ввод не закрывает: реплика встанет в очередь
const waitReason: Partial<Record<Phase, string>> = {
  busy: 'Нина занята: ответит, когда освободится',
  waiting: 'Можно писать, ответит после',
  generating: 'Можно писать, ответит после',
};

export function Composer({ draft, onDraft, onSend, onCancel, phase, busy }: Props) {
  const area = useRef<HTMLTextAreaElement>(null);
  const [focused, setFocused] = useState(false);
  const active = phase === 'waiting' || phase === 'generating';
  const hint = busy ? waitReason.busy : (waitReason[phase] ?? '');
  const canSend = draft.trim() !== '';

  useEffect(() => {
    const node = area.current;
    if (!node) return;
    node.style.height = 'auto';
    node.style.height = `${Math.min(node.scrollHeight, 160)}px`;
  }, [draft]);

  return (
    <form
      className="border-t border-line bg-bg px-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] pt-3"
      onSubmit={(event) => {
        event.preventDefault();
        if (!canSend) return;
        onSend(draft);
      }}
    >
      <div
        className={`flex items-end gap-2 rounded-[18px] border bg-surface px-3 py-2 transition-colors ${
          focused ? 'border-accent' : 'border-line'
        }`}
      >
        <textarea
          ref={area}
          value={draft}
          rows={1}
          aria-busy={active}
          aria-label="Сообщение Нине"
          placeholder={hint || 'Написать Нине'}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
          onChange={(event) => onDraft(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) {
              event.preventDefault();
              if (canSend) onSend(draft);
            }
          }}
          className="max-h-40 flex-1 resize-none bg-transparent py-1.5 font-speech text-[15px] leading-snug text-text outline-none placeholder:text-muted"
        />
        {active && (
          <Button type="button" size="icon" variant="outline" onClick={onCancel} aria-label="Остановить ответ">
            <svg viewBox="0 0 24 24" className="h-4 w-4" fill="currentColor" aria-hidden>
              <rect x="7" y="7" width="10" height="10" rx="2" />
            </svg>
          </Button>
        )}
        {canSend && (
          <Button type="submit" size="icon" aria-label="Отправить">
            <svg viewBox="0 0 24 24" className="h-4 w-4" fill="currentColor" aria-hidden>
              <path d="M3.4 20.4 21 12 3.4 3.6 3.4 10.1 15 12 3.4 13.9z" />
            </svg>
          </Button>
        )}
      </div>
    </form>
  );
}
