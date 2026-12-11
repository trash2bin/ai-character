import * as Tabs from '@radix-ui/react-tabs';
import { cn } from '../../lib/utils';

export function Panel({ className, onClose }: { className?: string; onClose?: () => void }) {
  return (
    <Tabs.Root defaultValue="character" className={cn('flex h-full flex-col', className)}>
      <div className="flex items-center border-b border-line pr-2">
        <Tabs.List className="flex flex-1 gap-1 px-2 pt-2" aria-label="Панель">
          <Tab value="character">Персонаж</Tab>
          <Tab value="talk">Общение</Tab>
        </Tabs.List>
        {onClose && (
          <button
            type="button"
            onClick={onClose}
            aria-label="Закрыть панель"
            className="rounded-lg p-2 text-muted transition-colors hover:bg-surface-2 hover:text-text lg:hidden"
          >
            <svg viewBox="0 0 24 24" className="h-4 w-4" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden>
              <path d="M6 6l12 12M18 6 6 18" />
            </svg>
          </button>
        )}
      </div>
      <Tabs.Content value="character" className="flex-1 overflow-y-auto p-4">
        <div className="rounded-[13px] border border-line bg-surface-2 p-4">
          <p className="font-display text-[15px]">Нина Ковалёва, 33</p>
          <p className="mt-1 text-[13px] leading-relaxed text-muted">
            Помощник киномеханика в кинотеатре «Аврора», Санкт-Петербург. Карточка наполнится вместе с профилем
            персонажа.
          </p>
        </div>
      </Tabs.Content>
      <Tabs.Content value="talk" className="flex-1 overflow-y-auto p-4">
        <div className="rounded-[13px] border border-dashed border-line p-4 text-[13px] leading-relaxed text-muted">
          Настройки общения появятся вместе с адаптацией: инициатива, краткость, юмор и просьба словами.
        </div>
      </Tabs.Content>
    </Tabs.Root>
  );
}

function Tab({ value, children }: { value: string; children: string }) {
  return (
    <Tabs.Trigger
      value={value}
      className="rounded-t-lg px-3 py-2 text-[13px] text-muted data-[state=active]:bg-surface data-[state=active]:text-text"
    >
      {children}
    </Tabs.Trigger>
  );
}
