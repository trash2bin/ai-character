// Тонкая обёртка над API: разбор единого формата ошибок и типы ответов.
export type ApiErrorBody = {
  error: { code: string; message: string; request_id: string; retryable: boolean };
};

export class ApiError extends Error {
  readonly code: string;
  readonly requestId: string;
  readonly retryable: boolean;
  readonly status: number;

  constructor(status: number, body: Partial<ApiErrorBody>) {
    super(body.error?.message ?? 'Запрос не удался');
    this.status = status;
    this.code = body.error?.code ?? 'unknown';
    this.requestId = body.error?.request_id ?? '';
    this.retryable = body.error?.retryable ?? false;
  }
}

export type Role = 'user' | 'assistant' | 'tool' | 'system';

// source отличает событие жизни от ответа персонажа, reaction приходит готовой из истории
export type Message = { seq: number; role: Role; text: string; source?: string; reaction?: string | null };

export type Page = { conversation_id: string; messages: Message[]; next_cursor?: string; queued?: string[] };

export type State = {
  conversation_id: string;
  session_id: string;
  status: string;
  busy: boolean;
  queued: number;
};

export type Turn = { conversation_id: string; session_id?: string; queued?: boolean };

export type EventKind =
  | 'text'
  | 'thinking'
  | 'tool_args_delta'
  | 'status'
  | 'tool_started'
  | 'tool_finished'
  | 'budget'
  | 'interaction'
  | 'completed'
  | 'final_text'
  | 'failed'
  | 'cancelled'
  | 'superseded'
  | 'expired'
  | 'warning'
  | 'reset';

export type AgentEvent = {
  session_id: string;
  kind: EventKind;
  text?: string;
  tool_call_id?: string;
  tool_name?: string;
  error?: string;
};

// cookie с идентичностью выдаётся первым ответом: два параллельных запроса без неё
// завели бы двух пользователей, и диалог достался бы тому, кто проиграл гонку
let bootstrap: Promise<CharacterCard> | null = null;
let identity: Promise<void> | null = null;

// кэшируется разобранный ответ, а не Response: тело читается один раз
function firstCall(): Promise<CharacterCard> {
  bootstrap ??= fetch('/api/character', { credentials: 'same-origin' })
    .then((response) => parse<CharacterCard>(response))
    .catch((error: unknown) => {
      bootstrap = null;
      throw error;
    });
  return bootstrap;
}

function identityReady(): Promise<void> {
  identity ??= firstCall().then(
    () => undefined,
    () => {
      identity = null;
    },
  );
  return identity;
}

async function parse<T>(response: Response): Promise<T> {
  if (!response.ok) {
    const body = (await response.json().catch(() => ({}))) as Partial<ApiErrorBody>;
    throw new ApiError(response.status, body);
  }
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
}

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  await identityReady();
  const send = () =>
    fetch(path, {
      credentials: 'same-origin',
      ...init,
      headers: { 'Content-Type': 'application/json', ...init?.headers },
    });
  let response = await send();
  // сервер погасил непригодную cookie и просит повторить: второй заход получит новую
  if (response.status === 401 && response.headers.get('X-Identity-Reset') === '1') {
    identity = null;
    bootstrap = null;
    await identityReady();
    response = await send();
  }
  return parse<T>(response);
}

export function sendMessage(conversationId: string, text: string): Promise<Turn> {
  return call<Turn>(`/api/conversations/${conversationId}/messages`, {
    method: 'POST',
    body: JSON.stringify({ text }),
  });
}

export function loadPage(conversationId: string, cursor?: string, limit = 30): Promise<Page> {
  const query = new URLSearchParams({ limit: String(limit) });
  if (cursor) query.set('cursor', cursor);
  return call<Page>(`/api/conversations/${conversationId}/messages?${query}`);
}

export function loadState(conversationId: string): Promise<State> {
  return call<State>(`/api/conversations/${conversationId}`);
}

export function cancelSession(sessionId: string): Promise<void> {
  return call<void>(`/api/sessions/${sessionId}/cancel`, { method: 'POST' });
}

export type CharacterProfile = {
  id: string;
  name: string;
  age: number;
  origin: string;
  job: string;
  biography: string;
  greeting: string;
  habits: string[];
  interests: string[];
  speech_quirks: string[];
  temperament: { mood_baseline: { valence: number; energy: number; tension: number }; label: string };
};

export type CharacterFriend = {
  slug: string;
  name: string;
  age: number;
  kind: string;
  role: string;
  relation: string;
  warmth: number;
  met: string;
  archived: boolean;
};

export type CharacterCard = {
  profile: CharacterProfile;
  friends: CharacterFriend[];
  topics: { slug: string; label: string; synonyms: string[] }[];
  version: number;
};

export function loadCharacter(): Promise<CharacterCard> {
  return firstCall();
}

// первая реплика канона: в пустом диалоге она появляется один раз
export function openConversation(conversationId: string): Promise<Message> {
  return call<Message>(`/api/conversations/${conversationId}/opening`, { method: 'POST' });
}

// правка канона из админ-панели: без флага на сервере маршрута нет
export function saveGreeting(greeting: string): Promise<{ version: number }> {
  return call<{ version: number }>('/api/admin/character/greeting', {
    method: 'PUT',
    body: JSON.stringify({ greeting }),
  });
}

export type CharacterRule = {
  slug: string;
  text: string;
  enabled: boolean;
  position: number;
};

// правила поведения: их правят в приёмке, промпт собирается из них
export function loadRules(): Promise<{ rules: CharacterRule[] }> {
  return call<{ rules: CharacterRule[] }>('/api/admin/character/rules');
}

export function saveRules(rules: { slug?: string; text: string; enabled: boolean }[]): Promise<{ version: number }> {
  return call<{ version: number }>('/api/admin/character/rules', {
    method: 'PUT',
    body: JSON.stringify({ rules }),
  });
}

// сброс диалога в приёмке: удаляет переписку, чтобы проверить новый разговор с чистого листа
export function resetConversation(conversationId: string): Promise<void> {
  return call<void>(`/api/admin/conversations/${conversationId}`, { method: 'DELETE' });
}

export type ClientConfig = { admin: boolean };

// что включено на сервере: без флага админ-панели в клиенте нет вовсе
export function loadConfig(): Promise<ClientConfig> {
  return call<ClientConfig>('/api/config');
}

export type LifeImpact = { valence: number; energy: number; tension: number };

export type LifeArc = { id: string; title: string; summary: string; active: boolean };

export type LifeEvent = {
  id: string;
  arc: string;
  kind: string;
  text: string;
  place: string;
  news_topic: string;
  friends: string[];
  mood_impact: LifeImpact;
  tell_user: boolean;
  chance_per_hour: number;
  min_gap_hours: number;
  active: boolean;
};

export type LifeCatalog = { arcs: LifeArc[]; events: LifeEvent[] };

// журнал жизни целиком: админка показывает и выключенные записи
export function loadLife(): Promise<LifeCatalog> {
  return call<LifeCatalog>('/api/admin/life');
}

export type LifeEventInput = {
  arc: string;
  kind: string;
  text: string;
  place: string;
  news_topic: string;
  friends: string[];
  mood_impact: LifeImpact;
  tell_user: boolean;
  chance_per_hour: number;
  min_gap_hours: number;
  active: boolean;
};

export function saveLifeEvent(slug: string, input: LifeEventInput): Promise<LifeEvent> {
  return call<LifeEvent>(`/api/admin/life/events/${encodeURIComponent(slug)}`, {
    method: 'PUT',
    body: JSON.stringify(input),
  });
}

export function saveLifeArc(slug: string, input: { title: string; summary: string; active: boolean }): Promise<LifeArc> {
  return call<LifeArc>(`/api/admin/life/arcs/${encodeURIComponent(slug)}`, {
    method: 'PUT',
    body: JSON.stringify(input),
  });
}

// итог прожитых часов: слоты времени, публикации и то, что схлопнулось в сводку
export type LifeAdvance = { slots: number; published: number; collapsed: number; first_run: boolean };

// сдвигает время жизни персонажа: этим проверяют «вернулся позже»
export function advanceLife(conversationId: string, hours: number): Promise<LifeAdvance> {
  return call<LifeAdvance>('/api/admin/life/advance', {
    method: 'POST',
    body: JSON.stringify({ conversation_id: conversationId, hours }),
  });
}

// новость, побывавшая в контексте диалога: заголовок, источник и ссылка
export type NewsItem = {
  title: string;
  why: string;
  summary: string;
  url: string;
  source: string;
  level: string;
  published_at: string;
};

export type NewsSourceStatus = {
  id: string;
  name: string;
  level: string;
  active: boolean;
  last_success_at?: string;
  last_error?: string;
};

export type NewsStatus = { last_success_at?: string; sources: NewsSourceStatus[] };

export function loadNews(conversationId: string): Promise<{ items: NewsItem[] }> {
  return call<{ items: NewsItem[] }>(`/api/news?conversation_id=${encodeURIComponent(conversationId)}`);
}

export function adminNews(): Promise<NewsStatus> {
  return call<NewsStatus>('/api/admin/news');
}

export function adminRefreshNews(): Promise<{
  sources: number;
  saved: number;
  failed: { source: string; error: string }[];
  status: NewsStatus;
}> {
  return call('/api/admin/news/refresh', { method: 'POST' });
}

export type MoodAxes = { valence: number; energy: number; tension: number };

export type MoodChange = {
  source: string;
  reason: string;
  source_ref?: string;
  delta: MoodAxes;
  before: MoodAxes;
  after: MoodAxes;
  at: string;
};

export type MoodView = { label: string; axes: MoodAxes; changes: MoodChange[] };

export function loadMood(): Promise<MoodView> {
  return call<MoodView>('/api/mood?limit=20');
}

export function resetMood(): Promise<{ label: string; axes: MoodAxes }> {
  return call<{ label: string; axes: MoodAxes }>('/api/mood/reset', { method: 'POST' });
}

export function adminMood(delta: MoodAxes): Promise<{ label: string; axes: MoodAxes }> {
  return call<{ label: string; axes: MoodAxes }>('/api/admin/mood', { method: 'PUT', body: JSON.stringify(delta) });
}

export function adminResetMood(): Promise<{ label: string; axes: MoodAxes }> {
  return call<{ label: string; axes: MoodAxes }>('/api/admin/mood/reset', { method: 'POST' });
}

export type MemoryFact = {
  id: number;
  subject_kind: 'user' | 'character' | 'friend';
  subject_ref?: string;
  property: string;
  value: string;
  importance: number;
  created_at: string;
  deletable: boolean;
};

export type MemoryFacts = { facts: MemoryFact[]; total: number };

export type MemoryEvent = {
  id: number;
  action: 'created' | 'superseded' | 'deleted';
  actor: 'model' | 'human';
  snapshot?: Record<string, unknown>;
  created_at: string;
};

export function loadMemory(): Promise<MemoryFacts> {
  return call<MemoryFacts>('/api/memory');
}

export function loadMemoryHistory(factId: number): Promise<{ events: MemoryEvent[] }> {
  return call<{ events: MemoryEvent[] }>(`/api/memory/${factId}/history`);
}

export function fixMemoryFact(factId: number, value: string, importance: number): Promise<MemoryFact> {
  return call<MemoryFact>(`/api/memory/${factId}`, { method: 'PUT', body: JSON.stringify({ value, importance }) });
}

export function deleteMemoryFact(factId: number): Promise<void> {
  return call<void>(`/api/memory/${factId}`, { method: 'DELETE' });
}

// предпочтения к манере: те же факты памяти, но отдельной группой и с забыванием всех
export function loadPreferences(): Promise<{ preferences: MemoryFact[] }> {
  return call<{ preferences: MemoryFact[] }>('/api/preferences');
}

export function forgetPreferences(): Promise<void> {
  return call<void>('/api/preferences', { method: 'DELETE' });
}

// реакция на реплику: повторный клик по той же снимает её
export function setReaction(conversationId: string, seq: number, reaction: string): Promise<void> {
  return call<void>(`/api/conversations/${conversationId}/messages/${seq}/reaction`, {
    method: 'PUT',
    body: JSON.stringify({ reaction }),
  });
}

export function clearReaction(conversationId: string, seq: number): Promise<void> {
  return call<void>(`/api/conversations/${conversationId}/messages/${seq}/reaction`, { method: 'DELETE' });
}


export type CompactionState = {
  estimate: number;
  uncovered: number;
  uncovered_tokens: number;
  has_summary: boolean;
  covers_until_seq?: number;
  tail_messages: number;
  tail_budget_tokens: number;
  soft_tokens: number;
  hard_tokens: number;
  running: boolean;
};

export type CompactionRun = {
  id: number;
  trigger: string;
  before_tokens: number;
  after_tokens: number;
  summary_id?: number;
  model: string;
  cost_usd: number;
  error?: string;
  at: string;
};

export type CompactionJournal = { runs: CompactionRun[]; state: CompactionState };

export function loadCompaction(conversationId: string): Promise<CompactionJournal> {
  return call<CompactionJournal>(`/api/admin/compaction?conversation_id=${encodeURIComponent(conversationId)}`);
}

export function startCompaction(
  conversationId: string,
): Promise<{ started: boolean; reason?: string; state: CompactionState }> {
  return call('/api/admin/compaction', { method: 'POST', body: JSON.stringify({ conversation_id: conversationId }) });
}

export function rollbackCompaction(conversationId: string): Promise<{ covers_until_seq: number; narrative: string }> {
  return call(`/api/admin/compaction/rollback?conversation_id=${encodeURIComponent(conversationId)}`, {
    method: 'POST',
  });
}
