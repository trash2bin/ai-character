// Первый экран пустого диалога: ничего не говорит за персонажа, только приглашает написать.

import { Avatar } from './Avatar';

export function EmptyState() {
  return (
    <div className="flex flex-col items-center justify-center gap-3 py-16 text-center">
      <Avatar px={96} />
      <p className="font-display text-[17px] font-semibold">Нина</p>
      <p className="max-w-[26ch] font-speech text-[13px] leading-relaxed text-muted">
        Напиши первым, она ответит.
      </p>
    </div>
  );
}
