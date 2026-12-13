import { useEffect, useLayoutEffect, useRef } from 'react';
import { Bubble } from './Bubble';
import { EmptyState } from './EmptyState';
import { ServiceLine } from './ServiceLine';
import { StatusLine } from './StatusLine';
import { TypingBubble } from './TypingBubble';
import type { Phase, ShownMessage } from '../../hooks/useConversation';

type Props = {
  messages: ShownMessage[];
  conversationId?: string;
  phase: Phase;
  streaming: boolean;
  hasStreamedText: boolean;
  statusText: string;
  hasOlder: boolean;
  loadingOlder: boolean;
  serviceLines: string[];
  onLoadOlder: () => void;
  onCancel: () => void;
};

export function MessageList({
  messages,
  conversationId,
  phase,
  streaming,
  hasStreamedText,
  statusText,
  hasOlder,
  loadingOlder,
  serviceLines,
  onLoadOlder,
  onCancel,
}: Props) {
  const scroller = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const previous = useRef({ count: 0, firstSeq: 0, height: 0 });

  useLayoutEffect(() => {
    const node = scroller.current;
    if (!node) return;
    const firstSeq = messages[0]?.seq ?? 0;
    const olderPrepended = previous.current.firstSeq > 0 && firstSeq < previous.current.firstSeq;
    if (olderPrepended) {
      // сохраняем точку чтения: лента выросла вверх на разницу высот
      node.scrollTop += node.scrollHeight - previous.current.height;
    } else if (pinned.current || previous.current.count === 0) {
      node.scrollTop = node.scrollHeight;
    }
    previous.current = { count: messages.length, firstSeq, height: node.scrollHeight };
  }, [messages, streaming, statusText]);

  useEffect(() => {
    const node = scroller.current;
    if (!node) return;
    const onScroll = () => {
      pinned.current = node.scrollHeight - node.scrollTop - node.clientHeight < 80;
      if (node.scrollTop < 120 && hasOlder && !loadingOlder) onLoadOlder();
    };
    node.addEventListener('scroll', onScroll, { passive: true });
    return () => node.removeEventListener('scroll', onScroll);
  }, [hasOlder, loadingOlder, onLoadOlder]);

  const cancelled = phase === 'cancelled';

  return (
    <div ref={scroller} className="flex-1 overflow-y-auto overscroll-contain px-3 py-4 sm:px-6" aria-label="Переписка">
      <div className="mx-auto flex w-full max-w-3xl flex-col gap-2.5">
        {loadingOlder && <p className="py-2 text-center text-[12px] text-muted">Загружаю раньше…</p>}
        {!hasOlder && messages.length > 0 && (
          <p className="py-2 text-center text-[12px] text-muted">Начало переписки</p>
        )}
        {messages.length === 0 && phase !== 'loading' && <EmptyState />}
        {messages.map((message, index) =>
          message.source === 'machine' ? (
            <ServiceLine key={message.seq} text={message.text} />
          ) : (
            <Bubble
              key={message.seq}
              message={message}
              conversationId={conversationId}
              streaming={streaming && index === messages.length - 1 && message.role === 'assistant'}
              cancelled={cancelled && index === messages.length - 1 && message.role === 'assistant'}
            />
          ),
        )}
        {serviceLines.map((line) => (
          <ServiceLine key={line} text={line} />
        ))}
        {streaming && !hasStreamedText && <TypingBubble />}
        <StatusLine phase={phase} statusText={statusText} hasText={hasStreamedText} onCancel={onCancel} />
      </div>
    </div>
  );
}
