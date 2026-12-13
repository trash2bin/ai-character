import { useEffect, useState } from 'react';
import { Composer } from './components/chat/Composer';
import { LiveRegion } from './components/chat/LiveRegion';
import { Avatar } from './components/chat/Avatar';
import { MessageList } from './components/chat/MessageList';
import { TypingDots } from './components/chat/TypingDots';
import { Panel } from './components/panel/Panel';
import { Button } from './components/ui/button';
import { useConversation } from './hooks/useConversation';
import { loadConfig, loadMood } from './lib/api';

export function App() {
  const chat = useConversation();
  const [panelOpen, setPanelOpen] = useState(false);
  const [admin, setAdmin] = useState(false);
  const [wide, setWide] = useState(() => window.matchMedia('(min-width: 1024px)').matches);
  const [mood, setMood] = useState('');

  useEffect(() => {
    let cancelled = false;
    const refresh = () =>
      void loadMood()
        .then((view) => {
          if (!cancelled) setMood(view.label);
        })
        .catch(() => undefined);
    refresh();
    window.addEventListener('mood-changed', refresh);
    return () => {
      cancelled = true;
      window.removeEventListener('mood-changed', refresh);
    };
  }, []);

  useEffect(() => {
    const query = window.matchMedia('(min-width: 1024px)');
    const onChange = (event: MediaQueryListEvent) => setWide(event.matches);
    query.addEventListener('change', onChange);
    return () => query.removeEventListener('change', onChange);
  }, []);

  useEffect(() => {
    let cancelled = false;
    void loadConfig()
      .then((config) => {
        if (!cancelled) setAdmin(config.admin);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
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
          <Avatar px={40} />
          <div className="min-w-0 flex-1">
            <h1 className="truncate font-display text-[15px] font-semibold">Нина</h1>
            <p className="flex items-center truncate text-[12px] text-muted">
              {mood && <span className="mr-1">{mood} ·</span>}
              {chat.busy ? 'занята' : chat.streaming ? <>печатает<TypingDots /></> : 'в сети'}
            </p>
          </div>
          <Button variant="ghost" size="sm" className="lg:hidden" onClick={() => setPanelOpen(true)}>
            О Нине
          </Button>
        </header>

        <MessageList
          messages={chat.messages}
          conversationId={chat.conversationId}
          phase={chat.phase}
          streaming={chat.streaming}
          hasStreamedText={chat.hasStreamedText}
          statusText={chat.statusText}
          hasOlder={chat.hasOlder}
          loadingOlder={chat.loadingOlder}
          serviceLines={chat.notice ? [...chat.serviceLines, chat.notice.text] : chat.serviceLines}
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
          <Panel
            admin={admin}
            conversationId={chat.conversationId}
            refreshKey={chat.turn}
            onResetConversation={chat.reset}
            onRefreshConversation={chat.refreshLatest}
          />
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
              <Panel
                admin={admin}
                conversationId={chat.conversationId}
                refreshKey={chat.turn}
                onClose={() => setPanelOpen(false)}
                onResetConversation={chat.reset}
                onRefreshConversation={chat.refreshLatest}
              />
            </aside>
          </>
        )
      )}
    </div>
  );
}
