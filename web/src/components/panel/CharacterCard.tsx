// Карточка персонажа: устойчивые черты, друзья и версия канона без обращения к переписке.
import { useEffect, useState } from 'react';
import { ApiError, loadCharacter, type CharacterCard } from '../../lib/api';
import { cn } from '../../lib/utils';

export function CharacterCardView() {
  const [card, setCard] = useState<CharacterCard | null>(null);
  const [failed, setFailed] = useState('');
  const [expanded, setExpanded] = useState(false);

  useEffect(() => {
    let cancelled = false;
    void loadCharacter()
      .then((loaded) => {
        if (!cancelled) setCard(loaded);
      })
      .catch((error) => {
        if (cancelled) return;
        setFailed(error instanceof ApiError && error.status === 401 ? 'Сессия не подтвердилась, обнови страницу.' : 'Карточка не загрузилась. Проверь, что канон загружен командой make seed-character.');
      });
    return () => {
      cancelled = true;
    };
  }, []);

  if (failed) {
    return (
      <div className="rounded-[13px] border border-dashed border-line p-4 text-[13px] leading-relaxed text-muted">
        {failed}
      </div>
    );
  }
  if (!card) {
    return <div className="rounded-[13px] border border-line bg-surface-2 p-4 text-[13px] text-muted">Загружаю…</div>;
  }

  const { profile, friends } = card;
  return (
    <div className="space-y-3">
      <section className="rounded-[13px] border border-line bg-surface-2 p-4">
        <p className="font-display text-[15px]">
          {profile.name}, {profile.age}
        </p>
        <p className="mt-1 text-[13px] leading-relaxed text-muted">
          {profile.job}. Родом из {profile.origin}.
        </p>
        <p className={cn('mt-3 text-[13px] leading-relaxed', expanded ? '' : 'line-clamp-5')}>{profile.biography}</p>
        <button
          type="button"
          onClick={() => setExpanded((current) => !current)}
          className="mt-1 text-[12px] text-accent hover:underline"
        >
          {expanded ? 'Свернуть' : 'Читать дальше'}
        </button>
      </section>

      <Traits title="Привычки" items={profile.habits} />
      <Traits title="Интересы" items={profile.interests} />
      <Traits title="Как говорит" items={profile.speech_quirks} />

      <section className="rounded-[13px] border border-line bg-surface-2 p-4">
        <p className="text-[13px] font-medium">Близкие люди</p>
        <ul className="mt-2 space-y-3">
          {friends
            .filter((friend) => !friend.archived)
            .map((friend) => (
              <li key={friend.slug}>
                <p className="text-[13px]">
                  {friend.name} <span className="text-muted">· {friend.relation}</span>
                </p>
                <p className="mt-1 text-[12px] leading-relaxed text-muted">{friend.role}</p>
              </li>
            ))}
        </ul>
      </section>

      <p className="px-1 text-[11px] text-muted">Версия канона {card.version}</p>
    </div>
  );
}

function Traits({ title, items }: { title: string; items: string[] }) {
  if (items.length === 0) return null;
  return (
    <section className="rounded-[13px] border border-line bg-surface-2 p-4">
      <p className="text-[13px] font-medium">{title}</p>
      <ul className="mt-2 space-y-1 text-[13px] leading-relaxed text-muted">
        {items.map((item) => (
          <li key={item}>{item}</li>
        ))}
      </ul>
    </section>
  );
}
