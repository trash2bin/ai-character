// Отдельная область объявлений: статус хода и готовый ответ, а не каждое слово.
export function LiveRegion({ phase, text }: { phase: string; text: string }) {
  const message =
    phase === 'waiting'
      ? 'Нина печатает'
      : phase === 'generating'
        ? 'Нина отвечает'
        : phase === 'failed'
          ? 'Ошибка ответа'
          : phase === 'cancelled'
            ? 'Ответ остановлен'
            : text;
  return (
    <p className="sr-only" aria-live="polite" aria-atomic="true">
      {message}
    </p>
  );
}
