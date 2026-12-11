import type { Message } from '../../lib/api';
import { cn } from '../../lib/utils';
import { Markdown } from './Markdown';

type Props = { message: Message; streaming?: boolean; cancelled?: boolean };

export function Bubble({ message, streaming, cancelled }: Props) {
  const mine = message.role === 'user';
  return (
    <div className={cn('flex w-full', mine ? 'justify-end' : 'justify-start')}>
      <div
        className={cn(
          'max-w-[82%] rounded-bubble px-4 py-3 font-speech text-[15px] leading-[1.55] shadow-[0_1px_0_rgba(0,0,0,0.18)] sm:max-w-[74%]',
          mine ? 'rounded-br-md bg-bubble-me text-text' : 'rounded-bl-md bg-surface text-text',
        )}
      >
        {mine ? <p className="whitespace-pre-wrap">{message.text}</p> : <Markdown text={message.text} />}
        {streaming && (
          <span className="ml-0.5 inline-block h-[1em] w-[2px] animate-pulse bg-accent align-[-0.15em]" aria-hidden />
        )}
        {cancelled && <p className="mt-1.5 text-[12px] text-muted">Остановлено</p>}
      </div>
    </div>
  );
}
