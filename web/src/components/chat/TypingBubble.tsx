// Пузырь с тремя точками: так мессенджеры показывают, что собеседник ещё не начал писать.
export function TypingBubble() {
  return (
    <div className="flex w-full justify-start" aria-hidden>
      <div className="flex items-center gap-1.5 rounded-bubble rounded-bl-md bg-surface px-4 py-4">
        {[0, 1, 2].map((index) => (
          <span
            key={index}
            className="h-2 w-2 animate-bounce rounded-full bg-muted"
            style={{ animationDelay: `${index * 140}ms`, animationDuration: '1s' }}
          />
        ))}
      </div>
    </div>
  );
}
