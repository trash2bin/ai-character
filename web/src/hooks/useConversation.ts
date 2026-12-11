// Состояние переписки: история по номерам реплик, отправка, поток сессии и восстановление.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ApiError,
  cancelSession,
  loadPage,
  loadState,
  sendMessage,
  type Message,
  type Page,
} from '../lib/api';
import { SessionStream, StreamError, decodeEvent } from '../lib/sse';

export type Phase =
  | 'loading'
  | 'idle'
  | 'sending'
  | 'waiting'
  | 'generating'
  | 'cancelled'
  | 'failed'
  | 'busy'
  | 'offline';

export type Failure = { message: string; retryable: boolean; requestId: string; kind: 'send' | 'turn' | 'stream' };

const conversationKey = 'nina.conversation';
const draftKey = 'nina.draft';
const terminalKinds = new Set(['completed', 'failed', 'cancelled', 'superseded', 'expired']);
const busyPoll = 3000;

function readStore(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function writeStore(key: string, value: string): void {
  try {
    if (value) localStorage.setItem(key, value);
    else localStorage.removeItem(key);
  } catch {
    // приватный режим: состояние живёт только в памяти
  }
}

function newConversationId(): string {
  const random = Math.random().toString(36).slice(2, 10);
  return `c-${Date.now().toString(36)}-${random}`;
}

function storedConversationId(): string {
  const stored = readStore(conversationKey);
  if (stored) return stored;
  const created = newConversationId();
  writeStore(conversationKey, created);
  return created;
}

function mergePages(current: Message[], incoming: Message[]): Message[] {
  const bySeq = new Map<number, Message>();
  for (const message of current) bySeq.set(message.seq, message);
  for (const message of incoming) bySeq.set(message.seq, message);
  return [...bySeq.values()].sort((left, right) => left.seq - right.seq);
}

export function useConversation() {
  const [conversationId] = useState(storedConversationId);
  const [messages, setMessages] = useState<Message[]>([]);
  const [streamed, setStreamed] = useState('');
  const [cancelledText, setCancelledText] = useState('');
  const [serviceLines, setServiceLines] = useState<string[]>([]);
  const [statusText, setStatusText] = useState('');
  const [phase, setPhase] = useState<Phase>('loading');
  const [failure, setFailure] = useState<Failure | null>(null);
  const [sessionId, setSessionId] = useState('');
  const [busy, setBusy] = useState(false);
  const [cursor, setCursor] = useState<string | undefined>();
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [draft, setDraftState] = useState(() => readStore(draftKey) ?? '');

  const streamRef = useRef<SessionStream | null>(null);
  const streamedRef = useRef('');
  const lastSentRef = useRef('');
  const finishedRef = useRef(false);
  const reconnectRef = useRef(0);

  const setDraft = useCallback((value: string) => {
    setDraftState(value);
    writeStore(draftKey, value);
  }, []);

  const detach = useCallback(() => {
    streamRef.current?.stop();
    streamRef.current = null;
  }, []);

  const refreshLatest = useCallback(async (): Promise<Page> => {
    const page = await loadPage(conversationId);
    setMessages((current) => mergePages(current, page.messages));
    setCursor((current) => current ?? page.next_cursor);
    return page;
  }, [conversationId]);

  const settle = useCallback(async () => {
    try {
      await refreshLatest();
    } finally {
      setStreamed('');
      streamedRef.current = '';
      setStatusText('');
      setPhase((current) => (current === 'cancelled' || current === 'failed' ? current : 'idle'));
    }
  }, [refreshLatest]);

  const attach = useCallback(
    (session: string, after?: string) => {
      detach();
      finishedRef.current = false;
      setSessionId(session);
      setStreamed('');
      streamedRef.current = '';
      setStatusText('');
      setPhase('waiting');
      const stream = new SessionStream(
        session,
        {
          onFrame: (frame) => {
            const event = decodeEvent(frame);
            if (!event) return;
            if (event.kind === 'reset') {
              void refreshLatest();
              setPhase('generating');
              return;
            }
            if (event.kind === 'text') {
              streamedRef.current += event.text ?? '';
              setStreamed(streamedRef.current);
              setPhase('generating');
              return;
            }
            if (event.kind === 'thinking') {
              setPhase('generating');
              return;
            }
            if (event.kind === 'status') {
              if (event.text) setStatusText(event.text);
              setPhase('generating');
              return;
            }
            if (event.kind === 'final_text' && event.text) {
              streamedRef.current = event.text;
              setStreamed(event.text);
              return;
            }
            if (event.kind === 'budget' || event.kind === 'warning') {
              const text = event.text ?? (event.kind === 'budget' ? 'ход упёрся в бюджет' : 'предупреждение');
              setServiceLines((current) => [...current, text]);
              return;
            }
            if (event.kind === 'failed') {
              finishedRef.current = true;
              setFailure({
                message: event.error ?? 'персонаж не ответил',
                retryable: true,
                requestId: '',
                kind: 'turn',
              });
              setPhase('failed');
              void settle();
              return;
            }
            if (event.kind === 'cancelled') {
              finishedRef.current = true;
              // частичный текст остаётся в ленте с пометкой: иначе человек теряет то, что уже прочитал
              setCancelledText(streamedRef.current);
              setStreamed('');
              streamedRef.current = '';
              setPhase('cancelled');
              void refreshLatest().catch(() => undefined);
              return;
            }
            if (terminalKinds.has(event.kind)) {
              finishedRef.current = true;
              setPhase('idle');
              void settle();
            }
          },
          onError: (error) => {
            finishedRef.current = true;
            setFailure({ message: error.message, retryable: true, requestId: '', kind: 'stream' });
            setPhase('offline');
            // история авторитетнее потока: незавершённый пузырь не должен висеть вторым ответом
            void settle().catch(() => undefined);
          },
          onFatal: (error) => {
            finishedRef.current = true;
            if (error instanceof StreamError && error.status === 404) {
              // буфер вытеснен или сессия не наша: поток не вернуть, читаем историю
              void settle();
              return;
            }
            setFailure({ message: error.message, retryable: false, requestId: '', kind: 'stream' });
            setPhase('offline');
          },
          onClose: () => {
            if (finishedRef.current) {
              void settle();
              return;
            }
            // поток закрылся штатно, но ход не закончился: догоняем с последнего номера
            if (reconnectRef.current >= 3) {
              setFailure({ message: 'поток прерван', retryable: true, requestId: '', kind: 'stream' });
              setPhase('offline');
              return;
            }
            reconnectRef.current += 1;
            attach(session, stream.lastEventId);
          },
        },
        after,
      );
      streamRef.current = stream;
      stream.start();
    },
    [detach, refreshLatest, settle],
  );

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const state = await loadState(conversationId);
        const page = await loadPage(conversationId);
        if (cancelled) return;
        setMessages(page.messages);
        setCursor(page.next_cursor);
        setBusy(state.busy);
        if (state.status === 'running' && state.session_id) {
          attach(state.session_id);
          return;
        }
        setPhase(state.busy ? 'busy' : 'idle');
      } catch (error) {
        if (cancelled) return;
        if (error instanceof ApiError && error.status === 404) {
          setPhase('idle');
          return;
        }
        setFailure({
          message: error instanceof Error ? error.message : 'история не загрузилась',
          retryable: true,
          requestId: error instanceof ApiError ? error.requestId : '',
          kind: 'stream',
        });
        setPhase('offline');
      }
    })();
    return () => {
      cancelled = true;
      detach();
    };
  }, [attach, conversationId, detach]);

  // занятость снимается сама: фоновый прогон живёт вне этого экрана
  useEffect(() => {
    if (!busy) return;
    const timer = setInterval(() => {
      void loadState(conversationId)
        .then((state) => {
          setBusy(state.busy);
          if (!state.busy) setPhase((current) => (current === 'busy' ? 'idle' : current));
        })
        .catch(() => undefined);
    }, busyPoll);
    return () => clearInterval(timer);
  }, [busy, conversationId]);

  const send = useCallback(
    async (text: string) => {
      const trimmed = text.trim();
      if (!trimmed || busy) return;
      if (phase === 'sending' || phase === 'waiting' || phase === 'generating') return;
      lastSentRef.current = trimmed;
      reconnectRef.current = 0;
      setCancelledText('');
      setServiceLines([]);
      setFailure(null);
      setDraft('');
      setPhase('sending');
      try {
        const turn = await sendMessage(conversationId, trimmed);
        await refreshLatest();
        attach(turn.session_id);
      } catch (error) {
        const api = error instanceof ApiError ? error : null;
        setFailure({
          message: api?.message ?? 'реплика не отправилась',
          retryable: api?.retryable ?? true,
          requestId: api?.requestId ?? '',
          kind: 'send',
        });
        setDraft(trimmed);
        if (api?.code === 'busy') {
          setBusy(true);
          setPhase('busy');
          return;
        }
        setPhase('failed');
      }
    },
    [attach, busy, conversationId, phase, refreshLatest, setDraft],
  );

  const retry = useCallback(() => {
    setFailure(null);
    if (phase === 'offline' && sessionId) {
      reconnectRef.current = 0;
      attach(sessionId);
      return;
    }
    if (phase === 'offline') {
      setPhase('loading');
      void refreshLatest()
        .then(() => setPhase('idle'))
        .catch(() => setPhase('offline'));
      return;
    }
    const text = lastSentRef.current;
    if (text) void send(text);
  }, [attach, phase, refreshLatest, send, sessionId]);

  const cancel = useCallback(async () => {
    if (!sessionId) return;
    try {
      await cancelSession(sessionId);
    } catch {
      setPhase('idle');
    }
  }, [sessionId]);

  const loadOlder = useCallback(async () => {
    if (!cursor || loadingOlder) return;
    setLoadingOlder(true);
    try {
      const page = await loadPage(conversationId, cursor);
      setMessages((current) => mergePages(current, page.messages));
      setCursor(page.next_cursor);
    } finally {
      setLoadingOlder(false);
    }
  }, [conversationId, cursor, loadingOlder]);

  const streaming = phase === 'sending' || phase === 'waiting' || phase === 'generating';

  const visible = useMemo(() => {
    const last = messages[messages.length - 1];
    const nextSeq = (last?.seq ?? 0) + 1;
    if (streamed && !(last?.role === 'assistant' && last.text === streamed)) {
      return [...messages, { seq: nextSeq, role: 'assistant' as const, text: streamed }];
    }
    if (streamed) return messages;
    if (cancelledText && last?.text !== cancelledText) {
      return [...messages, { seq: nextSeq, role: 'assistant' as const, text: cancelledText }];
    }
    return messages;
  }, [cancelledText, messages, streamed]);

  return {
    conversationId,
    messages: visible,
    phase,
    streaming,
    hasStreamedText: streamed.length > 0,
    statusText,
    failure,
    busy,
    draft,
    setDraft,
    serviceLines,
    hasOlder: Boolean(cursor),
    loadingOlder,
    send,
    retry,
    cancel,
    loadOlder,
  };
}
