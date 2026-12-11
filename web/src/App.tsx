import { useEffect, useState } from 'react';
import { Composer } from './components/chat/Composer';
import { LiveRegion } from './components/chat/LiveRegion';
import { MessageList } from './components/chat/MessageList';
import { TypingDots } from './components/chat/TypingDots';
import { Panel } from './components/panel/Panel';
import { Button } from './components/ui/button';
import { useConversation } from './hooks/useConversation';

export function App() {
  const chat = useConversation();
  const [panelOpen, setPanelOpen] = useState(false);
  const [wide, setWide] = useState(() => window.matchMedia('(min-width: 1024px)').matches);

  useEffect(() => {
    const query = window.matchMedia('(min-width: 1024px)');
    const onChange = (event: MediaQueryListEvent) => setWide(event.matches);
    query.addEventListener('change', onChange);
    return () => query.removeEventListener('change', onChange);
  }, []);

  useEffect(() => {
    if (wide) setPanelOpen(false);
  }, [wide]);

  useEffect(() => {
    if (!panelOpen) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setPanelOpen(false);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [panelOpen]);

  const lastAnswer = [...chat.messages].reverse().find((message) => message.role === 'assistant')?.text ?? '';

  return (
    <div className="flex h-full bg-bg text-text">
      <main className="flex min-w-0 flex-1 flex-col">
        <header className="flex items-center gap-3 border-b border-line bg-bg px-4 py-3">
          <picture>
            <source srcSet="/avatar/neutral-256.webp 256w, /avatar/neutral.webp 1024w" sizes="40px" type="image/webp" />
            <img
              src="/avatar/neutral-256.webp"
              alt=""
              className="h-10 w-10 rounded-full object-cover ring-1 ring-line"
            />
          </picture>
          <div className="min-w-0 flex-1">
            <h1 className="truncate font-display text-[15px] font-semibold">Нина</h1>
            <p className="flex items-center truncate text-[12px] text-muted">
              {chat.busy ? 'занята' : chat.streaming ? <>печатает<TypingDots /></> : 'в сети'}
            </p>
          </div>
          <Button variant="ghost" size="sm" className="lg:hidden" onClick={() => setPanelOpen(true)}>
            О Нине
          </Button>
        </header>

        {chat.failure && (
          <div className="flex items-center justify-between gap-3 border-b border-line bg-surface-2 px-4 py-2 text-[12px]">
            <span className="min-w-0 truncate text-muted">
              {chat.failure.message}
              {chat.failure.requestId && <span className="ml-2 text-muted">{chat.failure.requestId}</span>}
            </span>
            {chat.failure.retryable && (
              <Button size="sm" variant="outline" onClick={chat.retry}>
                {chat.failure.kind === 'turn' ? 'Ещё раз' : 'Повторить'}
              </Button>
            )}
          </div>
        )}

        <MessageList
          messages={chat.messages}
          phase={chat.phase}
          streaming={chat.streaming}
          hasStreamedText={chat.hasStreamedText}
          statusText={chat.statusText}
          hasOlder={chat.hasOlder}
          loadingOlder={chat.loadingOlder}
          serviceLines={chat.serviceLines}
          onLoadOlder={() => void chat.loadOlder()}
          onCancel={() => void chat.cancel()}
        />
        <LiveRegion phase={chat.phase} text={lastAnswer} />

        <Composer
          draft={chat.draft}
          onDraft={chat.setDraft}
          onSend={(text) => void chat.send(text)}
          onCancel={() => void chat.cancel()}
          phase={chat.phase}
          busy={chat.busy}
        />
      </main>

      {wide ? (
        <aside className="w-[20.5rem] shrink-0 border-l border-line bg-surface">
          <Panel />
        </aside>
      ) : (
        panelOpen && (
          <>
            <button
              type="button"
              aria-label="Закрыть панель"
              className="fixed inset-0 z-10 bg-bg/70"
              onClick={() => setPanelOpen(false)}
            />
            <aside className="fixed inset-y-0 right-0 z-20 w-[min(20rem,88vw)] border-l border-line bg-surface">
              <Panel onClose={() => setPanelOpen(false)} />
            </aside>
          </>
        )
      )}
    </div>
  );
}
