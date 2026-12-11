// Правка первой реплики из админ-панели: то же изменение создаёт новую версию канона.
import { useEffect, useState } from 'react';
import { ApiError, loadCharacter, saveGreeting } from '../../lib/api';

export function GreetingEditor() {
  const [text, setText] = useState('');
  const [status, setStatus] = useState('');

  useEffect(() => {
    let cancelled = false;
    void loadCharacter()
      .then((card) => {
        if (!cancelled) setText(card.profile.greeting);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, []);

  const save = async () => {
    setStatus('Сохраняю…');
    try {
      const { version } = await saveGreeting(text);
      setStatus(`Сохранено, версия канона ${version}`);
    } catch (error) {
      const api = error instanceof ApiError ? error : null;
      setStatus(api?.status === 404 ? 'Правка недоступна: сервер запущен без ADMIN_MODE' : 'Не сохранилось');
    }
  };

  return (
    <div className="mt-4 rounded-[13px] border border-line bg-surface-2 p-4">
      <p className="text-[13px] font-medium">Первая реплика</p>
      <textarea
        value={text}
        onChange={(event) => setText(event.target.value)}
        rows={3}
        className="mt-2 w-full resize-none rounded-lg border border-line bg-surface px-3 py-2 text-[13px] leading-relaxed text-text outline-none focus:border-accent"
        aria-label="Первая реплика"
      />
      <div className="mt-2 flex items-center justify-between gap-2">
        <span className="text-[11px] text-muted">{status}</span>
        <button
          type="button"
          onClick={() => void save()}
          className="rounded-lg bg-accent px-3 py-1.5 text-[13px] font-medium text-surface transition-opacity hover:opacity-90"
        >
          Сохранить
        </button>
      </div>
    </div>
  );
}
