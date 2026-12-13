import { memo } from 'react';
import type { ShownMessage } from '../../hooks/useConversation';
import { cn } from '../../lib/utils';
import { Markdown } from './Markdown';
import { ReactionPill } from './ReactionPill';

type Props = { message: ShownMessage; conversationId?: string; streaming?: boolean; cancelled?: boolean };

// лента не перерисовывается на каждый кусок текста: меняется только растущий пузырь
export const Bubble = memo(function Bubble({ message, conversationId, streaming, cancelled }: Props) {
  const mine = message.role === 'user';
  return (
    <div
      className={cn('flex w-full', mine ? 'justify-end' : 'justify-start')}
      data-seq={message.seq}
      data-role={message.role}
      data-streaming={streaming ? 'true' : undefined}
    >
      <div className={cn('group relative flex max-w-[82%] flex-col gap-1 sm:max-w-[74%]', mine ? 'items-end' : 'items-start')}>
        <div
          className={cn(
            'rounded-bubble px-4 py-3 font-speech text-[15px] leading-[1.55] shadow-[0_1px_0_rgba(0,0,0,0.18)]',
            mine ? 'rounded-br-md bg-bubble-me text-text' : 'rounded-bl-md bg-surface text-text',
          )}
        >
          {mine || streaming ? (
            // пока текст растёт, разметка не разбирается: недописанный markdown дёргает вёрстку
            <p className="whitespace-pre-wrap">
              {message.text}
              {streaming && <span className="ml-0.5 inline-block h-[0.95em] w-[2px] animate-pulse bg-accent align-[-0.1em]" aria-hidden />}
            </p>
          ) : (
            <Markdown text={message.text} />
          )}
          {cancelled && <p className="mt-1.5 text-[12px] text-muted">Остановлено</p>}
        </div>
        {!mine && !message.pending && !streaming && conversationId && (
          <ReactionPill conversationId={conversationId} seq={message.seq} reaction={message.reaction} />
        )}
      </div>
    </div>
  );
});
