// Новости диалога: что персонаж читал, со ссылкой на первоисточник.
import { useCallback, useEffect, useState } from 'react';
import { ApiError, loadNews, type NewsItem } from '../../lib/api';

function when(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleString('ru-RU', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });
}

export function NewsPanel({ conversationId, refreshKey }: { conversationId: string; refreshKey?: number }) {
  const [items, setItems] = useState<NewsItem[] | null>(null);
  const [status, setStatus] = useState('');

  const load = useCallback(async () => {
    if (!conversationId) {
      setStatus('Переписки ещё нет');
      return;
    }
    try {
      const answer = await loadNews(conversationId);
      setItems(answer.items);
      setStatus('');
    } catch (error) {
      setStatus(error instanceof ApiError ? error.message : 'Новости не загрузились');
    }
  }, [conversationId]);

  useEffect(() => {
    void load();
  }, [load, refreshKey]);

  return (
    <div className="rounded-[13px] border border-line bg-surface-2 p-4">
      <p className="text-[13px] font-medium">Новости в разговоре</p>
      <p className="mt-1 text-[12px] leading-relaxed text-muted">
        Что персонаж прочитал и чем именно. Ссылка открывает первоисточник, полный текст здесь не хранится.
      </p>
      {status && (
        <p className="mt-2 text-[11px] text-muted" aria-live="polite">
          {status}
        </p>
      )}
      {items && items.length === 0 && (
        <p className="mt-3 text-[12px] text-muted">Пока ни одной новости: персонаж о них ещё не говорил.</p>
      )}
      <ul className="mt-3 flex flex-col gap-3">
        {(items ?? []).map((item) => (
          <li key={`${item.url}-${item.published_at}`} className="text-[12px] leading-snug">
            <a
              href={item.url}
              target="_blank"
              rel="noreferrer noopener"
              className="text-text underline decoration-line underline-offset-2 hover:decoration-accent"
            >
              {item.title}
            </a>
            {item.summary && <span className="mt-1 block text-[11px] text-muted">{item.summary}</span>}
            <span className="mt-1 block text-[11px] text-muted">
              <a
                href={item.url}
                target="_blank"
                rel="noreferrer noopener"
                className="underline decoration-line underline-offset-2 hover:text-text"
              >
                {item.source}
              </a>{' '}
              · {item.level === 'city' ? 'город' : 'страна'} · {when(item.published_at)}
              {item.why && <> · {item.why}</>}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}
