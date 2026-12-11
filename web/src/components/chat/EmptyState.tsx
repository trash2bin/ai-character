// Первый экран пустого диалога: ничего не говорит за персонажа, только приглашает написать.
export function EmptyState() {
  return (
    <div className="flex flex-col items-center justify-center gap-3 py-16 text-center">
      <picture>
        <source srcSet="/avatar/neutral-256.webp 256w, /avatar/neutral.webp 1024w" sizes="96px" type="image/webp" />
        <img src="/avatar/neutral-256.webp" alt="" className="h-24 w-24 rounded-full object-cover ring-1 ring-line" />
      </picture>
      <p className="font-display text-[17px] font-semibold">Нина</p>
      <p className="max-w-[26ch] font-speech text-[13px] leading-relaxed text-muted">
        Напиши первым, она ответит.
      </p>
    </div>
  );
}
