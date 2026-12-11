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

export type Message = { seq: number; role: Role; text: string };

export type Page = { conversation_id: string; messages: Message[]; next_cursor?: string };

export type State = {
  conversation_id: string;
  session_id: string;
  status: string;
  busy: boolean;
};

export type Turn = { conversation_id: string; session_id: string };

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

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, {
    credentials: 'same-origin',
    ...init,
    headers: { 'Content-Type': 'application/json', ...init?.headers },
  });
  if (!response.ok) {
    const body = (await response.json().catch(() => ({}))) as Partial<ApiErrorBody>;
    throw new ApiError(response.status, body);
  }
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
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
  return call<CharacterCard>('/api/character');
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

// сброс диалога в приёмке: удаляет переписку, чтобы проверить новый разговор с чистого листа
export function resetConversation(conversationId: string): Promise<void> {
  return call<void>(`/api/admin/conversations/${conversationId}`, { method: 'DELETE' });
}

export type ClientConfig = { admin: boolean };

// что включено на сервере: без флага админ-панели в клиенте нет вовсе
export function loadConfig(): Promise<ClientConfig> {
  return call<ClientConfig>('/api/config');
}
