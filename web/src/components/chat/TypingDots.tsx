// Компактные точки для строки статуса в шапке.
export function TypingDots() {
  return (
    <span className="ml-1 inline-flex items-center gap-[3px] align-middle" aria-hidden>
      {[0, 1, 2].map((index) => (
        <span
          key={index}
          className="h-[3px] w-[3px] animate-bounce rounded-full bg-current"
          style={{ animationDelay: `${index * 140}ms`, animationDuration: '1s' }}
        />
      ))}
    </span>
  );
}
