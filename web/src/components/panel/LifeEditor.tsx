// Форма события жизни: список, правка и переключатели арок.
import { useEffect, useState } from 'react';
import {
  ApiError,
  loadLife,
  saveLifeArc,
  saveLifeEvent,
  type LifeArc,
  type LifeCatalog,
  type LifeEvent,
  type LifeEventInput,
} from '../../lib/api';

const KINDS: Array<[string, string]> = [
  ['work', 'работа'],
  ['friends', 'друзья'],
  ['city', 'город'],
  ['home', 'дом'],
  ['news', 'новости'],
];

const KIND_NAMES = new Map(KINDS);

const EMPTY: LifeEventInput = {
  arc: '',
  kind: 'work',
  text: '',
  place: '',
  news_topic: '',
  friends: [],
  mood_impact: { valence: 0, energy: 0, tension: 0 },
  tell_user: true,
  chance_per_hour: 0.04,
  min_gap_hours: 72,
  active: true,
};

export function LifeEditor() {
  const [catalog, setCatalog] = useState<LifeCatalog | null>(null);
  const [status, setStatus] = useState('');
  const [draft, setDraft] = useState<{ slug: string; input: LifeEventInput } | null>(null);
  const [busy, setBusy] = useState(false);

  const load = async () => {
    try {
      setCatalog(await loadLife());
      setStatus('');
    } catch (error) {
      setStatus(error instanceof ApiError && error.status === 404 ? 'Недоступно: сервер запущен без ADMIN_MODE' : 'Не получилось');
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const save = async () => {
    if (!draft) return;
    setBusy(true);
    setStatus('Сохраняю…');
    try {
      await saveLifeEvent(draft.slug, draft.input);
      setDraft(null);
      await load();
      setStatus('Сохранено');
    } catch (error) {
      setStatus(error instanceof ApiError && error.code === 'validation' ? 'Проверь поля: тип, текст, шанс' : 'Не получилось');
    } finally {
      setBusy(false);
    }
  };

  const toggleArc = async (arc: LifeArc) => {
    setBusy(true);
    try {
      await saveLifeArc(arc.ID, { title: arc.Title, summary: arc.Summary, active: !arc.Active });
      await load();
    } catch {
      setStatus('Не получилось');
    } finally {
      setBusy(false);
    }
  };

  const startNew = () => setDraft({ slug: '', input: { ...EMPTY } });
  const startEdit = (event: LifeEvent) =>
    setDraft({
      slug: event.ID,
      input: {
        arc: event.ArcID,
        kind: event.Kind,
        text: event.Text,
        place: event.PlaceSlug,
        news_topic: event.NewsTopic,
        friends: event.Friends ?? [],
        mood_impact: event.Impact,
        tell_user: event.TellUser,
        chance_per_hour: event.ChancePerHour,
        min_gap_hours: event.MinGapHours,
        active: event.Active,
      },
    });

  return (
    <div className="mt-4 rounded-[13px] border border-line bg-surface-2 p-4">
      <div className="flex items-center justify-between gap-2">
        <p className="text-[13px] font-medium">Жизнь персонажа</p>
        <button
          type="button"
          onClick={startNew}
          className="rounded-lg border border-line px-3 py-1.5 text-[12px] transition-colors hover:border-accent"
        >
          Новое событие
        </button>
      </div>
      <p className="mt-1 text-[12px] leading-relaxed text-muted">
        Выключенное событие не выпадает, но остаётся в истории. Арки переключаются здесь же.
      </p>
      <span className="mt-1 block text-[11px] text-muted">{status}</span>

      {catalog?.arcs && catalog.arcs.length > 0 && (
        <div className="mt-3 flex flex-wrap gap-2">
          {catalog.arcs.map((arc) => (
            <button
              key={arc.ID}
              type="button"
              onClick={() => void toggleArc(arc)}
              disabled={busy}
              title={arc.Summary}
              className={`rounded-full border px-2.5 py-1 text-[11px] transition-colors ${
                arc.Active ? 'border-accent text-text' : 'border-line text-muted line-through'
              }`}
            >
              {arc.Title}
            </button>
          ))}
        </div>
      )}

      {draft && (
        <div className="mt-3 flex flex-col gap-2 rounded-lg border border-line p-3">
          <input
            value={draft.slug}
            onChange={(event) => setDraft({ ...draft, slug: event.target.value })}
            placeholder="код события"
            className="rounded-lg border border-line bg-surface px-2 py-1.5 text-[12px] outline-none focus:border-accent"
          />
          <div className="flex flex-wrap gap-2">
            <select
              value={draft.input.kind}
              onChange={(event) => setDraft({ ...draft, input: { ...draft.input, kind: event.target.value } })}
              aria-label="тип события"
              className="rounded-lg border border-line bg-surface px-2 py-1.5 text-[12px]"
            >
              {KINDS.map(([value, name]) => (
                <option key={value} value={value}>
                  {name}
                </option>
              ))}
            </select>
            <select
              value={draft.input.arc}
              onChange={(event) => setDraft({ ...draft, input: { ...draft.input, arc: event.target.value } })}
              aria-label="арка"
              className="rounded-lg border border-line bg-surface px-2 py-1.5 text-[12px]"
            >
              <option value="">без арки</option>
              {(catalog?.arcs ?? []).map((arc) => (
                <option key={arc.ID} value={arc.ID}>
                  {arc.Title}
                </option>
              ))}
            </select>
          </div>
          <textarea
            value={draft.input.text}
            onChange={(event) => setDraft({ ...draft, input: { ...draft.input, text: event.target.value } })}
            placeholder="Что случилось, от первого лица"
            rows={3}
            className="resize-none rounded-lg border border-line bg-surface px-2 py-1.5 text-[12px] outline-none focus:border-accent"
          />
          <div className="flex flex-wrap gap-2">
            <input
              value={draft.input.place}
              onChange={(event) => setDraft({ ...draft, input: { ...draft.input, place: event.target.value } })}
              placeholder="место"
              className="w-28 rounded-lg border border-line bg-surface px-2 py-1.5 text-[12px]"
            />
            <input
              value={draft.input.chance_per_hour}
              onChange={(event) =>
                setDraft({ ...draft, input: { ...draft.input, chance_per_hour: Number(event.target.value) || 0 } })
              }
              type="number"
              step="0.01"
              min="0"
              max="1"
              className="w-20 rounded-lg border border-line bg-surface px-2 py-1.5 text-[12px]"
              aria-label="шанс в час"
            />
            <input
              value={draft.input.min_gap_hours}
              onChange={(event) =>
                setDraft({ ...draft, input: { ...draft.input, min_gap_hours: Number(event.target.value) || 0 } })
              }
              type="number"
              min="0"
              className="w-20 rounded-lg border border-line bg-surface px-2 py-1.5 text-[12px]"
              aria-label="минимальный интервал, часы"
            />
            <label className="flex items-center gap-1 text-[12px] text-muted">
              <input
                type="checkbox"
                checked={draft.input.tell_user}
                onChange={(event) => setDraft({ ...draft, input: { ...draft.input, tell_user: event.target.checked } })}
              />
              рассказать
            </label>
            <label className="flex items-center gap-1 text-[12px] text-muted">
              <input
                type="checkbox"
                checked={draft.input.active}
                onChange={(event) => setDraft({ ...draft, input: { ...draft.input, active: event.target.checked } })}
              />
              включено
            </label>
          </div>
          <div className="flex justify-end gap-2">
            <button type="button" onClick={() => setDraft(null)} className="px-2 py-1 text-[12px] text-muted">
              Отмена
            </button>
            <button
              type="button"
              onClick={() => void save()}
              disabled={busy || draft.slug.trim() === ''}
              className="rounded-lg border border-accent px-3 py-1.5 text-[12px] text-text disabled:opacity-60"
            >
              Сохранить
            </button>
          </div>
        </div>
      )}

      <ul className="mt-3 flex flex-col gap-1">
        {(catalog?.events ?? []).map((event) => (
          <li key={event.ID}>
            <button
              type="button"
              onClick={() => startEdit(event)}
              className="flex w-full items-start gap-2 rounded-lg px-2 py-1.5 text-left transition-colors hover:bg-surface"
            >
              <span className={`mt-1 h-1.5 w-1.5 shrink-0 rounded-full ${event.Active ? 'bg-accent' : 'bg-line'}`} />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-[12px]">{event.Text}</span>
                <span className="block text-[11px] text-muted">
                  {KIND_NAMES.get(event.Kind) ?? event.Kind} · {event.ChancePerHour.toFixed(2)}/час · пауза{' '}
                  {event.MinGapHours} ч
                </span>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}
