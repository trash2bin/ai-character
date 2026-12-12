import { useState } from 'react';
import * as Tabs from '@radix-ui/react-tabs';
import { AVATAR_STATES, Avatar } from '../chat/Avatar';
import { ApiError } from '../../lib/api';
import { CharacterCardView } from './CharacterCard';
import { GreetingEditor } from './GreetingEditor';
import { LifeEditor } from './LifeEditor';
import { MemoryPanel } from './MemoryPanel';
import { MoodCard } from './MoodCard';
import { NewsEditor } from './NewsEditor';
import { NewsPanel } from './NewsPanel';
import { RulesEditor } from './RulesEditor';
import { MoodEditor } from './MoodEditor';
import { cn } from '../../lib/utils';

const STATE_NAMES: Record<string, string> = {
  neutral: 'нейтральное',
  bright: 'оживлённое',
  calm: 'спокойное',
  low: 'подавленное',
  tired: 'уставшее',
  tense: 'напряжённое',
};

export function Panel({
  className,
  admin,
  conversationId,
  onClose,
  onResetConversation,
}: {
  className?: string;
  admin: boolean;
  conversationId?: string;
  onClose?: () => void;
  onResetConversation?: () => Promise<void>;
}) {
  return (
    <Tabs.Root defaultValue="character" className={cn('flex h-full flex-col', className)}>
      <div className="flex items-center border-b border-line pr-2">
        <Tabs.List className="flex flex-1 flex-wrap gap-1 px-2 py-2" aria-label="Панель">
          <Tab value="character">Персонаж</Tab>
          <Tab value="mood">Настроение</Tab>
          <Tab value="memory">Память</Tab>
          <Tab value="news">Новости</Tab>
          <Tab value="talk">Общение</Tab>
          {admin && <Tab value="admin">Админ панель</Tab>}
        </Tabs.List>
        {onClose && (
          <button
            type="button"
            onClick={onClose}
            aria-label="Закрыть панель"
            className="shrink-0 rounded-lg p-2 text-muted transition-colors hover:bg-surface-2 hover:text-text lg:hidden"
          >
            <svg viewBox="0 0 24 24" className="h-4 w-4" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden>
              <path d="M6 6l12 12M18 6 6 18" />
            </svg>
          </button>
        )}
      </div>
      <Tabs.Content value="character" className="flex-1 overflow-y-auto p-4">
        <CharacterCardView />
      </Tabs.Content>
      <Tabs.Content value="mood" className="flex-1 overflow-y-auto p-4">
        <MoodCard />
      </Tabs.Content>
      <Tabs.Content value="memory" className="flex-1 overflow-y-auto p-4">
        <MemoryPanel />
      </Tabs.Content>
      <Tabs.Content value="news" className="flex-1 overflow-y-auto p-4">
        <NewsPanel conversationId={conversationId ?? ''} />
      </Tabs.Content>
      <Tabs.Content value="talk" className="flex-1 overflow-y-auto p-4">
        <div className="rounded-[13px] border border-dashed border-line p-4 text-[13px] leading-relaxed text-muted">
          Настройки общения появятся вместе с адаптацией: инициатива, краткость, юмор и просьба словами.
        </div>
      </Tabs.Content>
      {admin && (
        <Tabs.Content value="admin" className="flex-1 overflow-y-auto p-4">
        <div className="rounded-[13px] border border-dashed border-line p-4 text-[13px] leading-relaxed text-muted">
          Прожить время, обновить новости, сбросить адаптацию и настроение. Кнопки появляются вместе с изменениями,
          которые их приносят, и работают только при включённом флаге на сервере.
        </div>
        <ResetConversation onReset={onResetConversation} />
        <GreetingEditor />
        <RulesEditor />
        <LifeEditor />
        <MoodEditor />
        <NewsEditor />
        <div className="mt-4 rounded-[13px] border border-line bg-surface-2 p-4">
          <p className="text-[13px] font-medium">Состояния аватара</p>
          <div className="mt-3 grid grid-cols-3 gap-3">
            {AVATAR_STATES.map((state) => (
              <figure key={state} className="flex flex-col items-center gap-1">
                <Avatar state={state} px={64} />
                <figcaption className="text-[11px] text-muted">{STATE_NAMES[state]}</figcaption>
              </figure>
            ))}
          </div>
        </div>
        </Tabs.Content>
      )}
    </Tabs.Root>
  );
}

// удаляет переписку целиком: иначе новый разговор начинается поверх старого
function ResetConversation({ onReset }: { onReset?: () => Promise<void> }) {
  const [status, setStatus] = useState('');
  const [busy, setBusy] = useState(false);
  if (!onReset) return null;

  const run = async () => {
    setBusy(true);
    setStatus('Удаляю диалог…');
    try {
      await onReset();
      setStatus('Диалог начат заново');
    } catch (error) {
      const api = error instanceof ApiError ? error : null;
      setStatus(api?.status === 404 ? 'Недоступно: сервер запущен без ADMIN_MODE' : 'Не получилось');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="rounded-[13px] border border-line bg-surface-2 p-4">
      <p className="text-[13px] font-medium">Диалог</p>
      <p className="mt-1 text-[12px] leading-relaxed text-muted">
        Удаляет всю переписку и начинает разговор заново, с первой реплики.
      </p>
      <div className="mt-3 flex items-center justify-between gap-2">
        <span className="text-[11px] text-muted">{status}</span>
        <button
          type="button"
          onClick={() => void run()}
          disabled={busy}
          className="rounded-lg border border-line px-3 py-1.5 text-[13px] text-text transition-colors hover:border-accent disabled:opacity-60"
        >
          Сбросить диалог
        </button>
      </div>
    </div>
  );
}

function Tab({ value, children }: { value: string; children: string }) {
  return (
    <Tabs.Trigger
      value={value}
      className="whitespace-nowrap rounded-t-lg px-3 py-2 text-[13px] text-muted data-[state=active]:bg-surface data-[state=active]:text-text"
    >
      {children}
    </Tabs.Trigger>
  );
}
