// Сбор новостей в приёмке: время последнего успеха, отказы источников и кнопка обновления.
import { useCallback, useEffect, useState } from 'react';
import { ApiError, adminNews, adminRefreshNews, type NewsStatus } from '../../lib/api';

function when(iso?: string): string {
  if (!iso) return 'ещё не собирали';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleString('ru-RU', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });
}

export function NewsEditor() {
  const [status, setStatus] = useState<NewsStatus | null>(null);
  const [message, setMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const [closed, setClosed] = useState(false);

  const load = useCallback(async () => {
    try {
      setStatus(await adminNews());
      setMessage('');
      setClosed(false);
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) {
        setClosed(true);
        setMessage('Недоступно: сервер запущен без ADMIN_MODE');
        return;
      }
      setMessage('Не получилось');
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const refresh = async () => {
    setBusy(true);
    setMessage('Собираю…');
    try {
      const result = await adminRefreshNews();
      setStatus(result.status);
      const failed = result.failed.length;
      setMessage(`Источников: ${result.sources}, новых новостей: ${result.saved}${failed > 0 ? `, отказов: ${failed}` : ''}`);
    } catch (error) {
      setMessage(error instanceof ApiError ? error.message : 'Не получилось');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="mt-4 rounded-[13px] border border-line bg-surface-2 p-4">
      <div className="flex items-center justify-between gap-2">
        <p className="text-[13px] font-medium">Новости</p>
        <button
          type="button"
          onClick={() => void refresh()}
          disabled={busy || closed}
          className="rounded-lg border border-line px-3 py-1.5 text-[12px] transition-colors hover:border-accent disabled:opacity-60"
        >
          Обновить
        </button>
      </div>
      <p className="mt-1 text-[12px] leading-relaxed text-muted">
        Сбор идёт при старте разговора, если данные устарели. Кнопка опрашивает источники сразу.
      </p>
      {!closed && (
        <p className="mt-1 text-[11px] text-muted">Последний успешный сбор: {when(status?.last_success_at)}</p>
      )}
      {message && <p className="mt-1 text-[11px] text-muted">{message}</p>}
      <ul className="mt-3 flex flex-col gap-1">
        {(status?.sources ?? []).map((source) => (
          <li key={source.id} className="flex items-start gap-2 text-[11px]">
            <span
              className={`mt-1 h-1.5 w-1.5 shrink-0 rounded-full ${
                !source.active ? 'bg-line' : source.last_error ? 'bg-danger' : 'bg-accent'
              }`}
            />
            <span className="min-w-0 flex-1">
              <span className={source.active ? 'text-text' : 'text-muted line-through'}>{source.name || source.id}</span>
              <span className="ml-1 text-muted">{source.level === 'city' ? 'город' : 'страна'}</span>
              {source.last_error && <span className="block text-muted">ошибка: {source.last_error}</span>}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}
