// Состояние переписки: история по номерам реплик, отправка, поток сессии и восстановление.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ApiError,
  cancelSession,
  loadPage,
  loadState,
  openConversation,
  resetConversation,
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

export type Notice = { text: string; requestId: string };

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
  const [conversationId, setConversationId] = useState(storedConversationId);
  const [messages, setMessages] = useState<Message[]>([]);
  const [streamed, setStreamed] = useState('');
  const [cancelledText, setCancelledText] = useState('');
  const [serviceLines, setServiceLines] = useState<string[]>([]);
  const [statusText, setStatusText] = useState('');
  const [phase, setPhase] = useState<Phase>('loading');
  const [notice, setNotice] = useState<Notice | null>(null);
  const [sessionId, setSessionId] = useState('');
  const healedRef = useRef(false);
  const [busy, setBusy] = useState(false);
  const [cursor, setCursor] = useState<string | undefined>();
  // своя реплика видна сразу: история подтвердит её только после фиксации хода
  const [pending, setPending] = useState('');
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [draft, setDraftState] = useState(() => readStore(draftKey) ?? '');

  const streamRef = useRef<SessionStream | null>(null);
  const streamedRef = useRef('');
  const finishedRef = useRef(false);
  const reconnectRef = useRef(0);
  const frameRef = useRef(0);
  const pendingRef = useRef('');

  const setDraft = useCallback((value: string) => {
    setDraftState(value);
    writeStore(draftKey, value);
  }, []);

  // текст приходит кусками чаще, чем успевает перерисоваться кадр: пачкаем состояние раз в кадр
  const pushStreamed = useCallback((text: string) => {
    streamedRef.current = text;
    if (frameRef.current) return;
    frameRef.current = requestAnimationFrame(() => {
      frameRef.current = 0;
      setStreamed(streamedRef.current);
    });
  }, []);

  const detach = useCallback(() => {
    streamRef.current?.stop();
    streamRef.current = null;
    if (frameRef.current) {
      cancelAnimationFrame(frameRef.current);
      frameRef.current = 0;
    }
  }, []);

  const markPending = useCallback((text: string) => {
    pendingRef.current = text;
    setPending(text);
  }, []);

  const refreshLatest = useCallback(async (): Promise<Page> => {
    const page = await loadPage(conversationId);
    setMessages((current) => mergePages(current, page.messages));
    setCursor((current) => current ?? page.next_cursor);
    // история догнала отправленную реплику: временная копия больше не нужна
    if (pendingRef.current && page.messages.some((item) => item.role === 'user' && item.text === pendingRef.current)) {
      markPending('');
    }
    return page;
  }, [conversationId, markPending]);

  // первая реплика приходит из канона: пустой диалог не должен выглядеть брошенным
  const openDialog = useCallback(async () => {
    try {
      const greeting = await openConversation(conversationId);
      setMessages((current) => mergePages(current, [greeting]));
    } catch (error) {
      // 404 значит, что диалог принадлежит прежней идентичности: свой заводим заново
      if (error instanceof ApiError && error.status === 404 && !healedRef.current) {
        healedRef.current = true;
        const fresh = newConversationId();
        writeStore(conversationKey, fresh);
        setConversationId(fresh);
      }
      // без канона диалог просто остаётся пустым
    }
  }, [conversationId]);

  // поток закончился, но история могла ещё не дописаться: текст держится до подтверждения,
  // иначе ответ пропадает на кадр и возвращается уже отформатированным
  const settle = useCallback(async () => {
    const page = await refreshLatest().catch(() => null);
    const answer = streamedRef.current;
    const stored = page?.messages.some((item) => item.role === 'assistant' && item.text.trim() === answer.trim());
    if (answer === '' || stored) {
      streamedRef.current = '';
      setStreamed('');
    }
    setStatusText('');
    setPhase((current) => (current === 'cancelled' || current === 'failed' ? current : 'idle'));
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
              pushStreamed(streamedRef.current + (event.text ?? ''));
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
              pushStreamed(event.text);
              return;
            }
            if (event.kind === 'budget' || event.kind === 'warning') {
              const text = event.text ?? (event.kind === 'budget' ? 'ход упёрся в бюджет' : 'предупреждение');
              setServiceLines((current) => [...current, text]);
              return;
            }
            if (event.kind === 'failed') {
              finishedRef.current = true;
              setNotice({ text: event.error ?? 'Нина не ответила', requestId: '' });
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
            setNotice({ text: error.message, requestId: '' });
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
            setNotice({ text: error.message, requestId: '' });
            setPhase('offline');
          },
          onClose: () => {
            if (finishedRef.current) {
              void settle();
              return;
            }
            // поток закрылся штатно, но ход не закончился: догоняем с последнего номера
            if (reconnectRef.current >= 3) {
              setNotice({ text: 'связь прервалась', requestId: '' });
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
    [detach, pushStreamed, refreshLatest, settle],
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
        if (page.messages.length === 0) void openDialog();
      } catch (error) {
        if (cancelled) return;
        if (error instanceof ApiError && error.status === 404) {
          setPhase('idle');
          void openDialog();
          return;
        }
        setNotice({
          text: error instanceof Error ? error.message : 'история не загрузилась',
          requestId: error instanceof ApiError ? error.requestId : '',
        });
        setPhase('offline');
      }
    })();
    return () => {
      cancelled = true;
      detach();
    };
  }, [attach, conversationId, detach, openDialog]);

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
      reconnectRef.current = 0;
      setCancelledText('');
      setServiceLines([]);
      setNotice(null);
      setDraft('');
      markPending(trimmed);
      setPhase('sending');
      try {
        const turn = await sendMessage(conversationId, trimmed);
        await refreshLatest();
        attach(turn.session_id);
      } catch (error) {
        const api = error instanceof ApiError ? error : null;
        setNotice({ text: api?.message ?? 'реплика не отправилась', requestId: api?.requestId ?? '' });
        markPending('');
        setDraft(trimmed);
        if (api?.code === 'busy') {
          setBusy(true);
          setPhase('busy');
          return;
        }
        setPhase('failed');
      }
    },
    [attach, busy, conversationId, markPending, phase, refreshLatest, setDraft],
  );

  // приёмка: старый диалог удаляется, новый начинается с первой реплики канона
  const reset = useCallback(async () => {
    await resetConversation(conversationId);
    detach();
    const next = newConversationId();
    // диалог заводится сразу, чтобы экран не начинался с пустого 404
    const greeting = await openConversation(next).catch(() => null);
    writeStore(conversationKey, next);
    setConversationId(next);
    setMessages(greeting ? [greeting] : []);
    setStreamed('');
    streamedRef.current = '';
    setCancelledText('');
    setPending('');
    pendingRef.current = '';
    setServiceLines([]);
    setNotice(null);
    setStatusText('');
    setCursor(undefined);
    setPhase('loading');
  }, [conversationId, detach]);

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
    const replySeq = nextSeq + 0.5;
    const shown = pending ? [...messages, { seq: nextSeq, role: 'user' as const, text: pending }] : [...messages];
    if (streamed) {
      // история авторитетнее потока: уже сохранённый ответ не показывается вторым
      if (last?.role === 'assistant' && last.text === streamed) return shown;
      shown.push({ seq: replySeq, role: 'assistant' as const, text: streamed });
      return shown;
    }
    if (cancelledText && last?.text !== cancelledText) {
      shown.push({ seq: replySeq, role: 'assistant' as const, text: cancelledText });
    }
    return shown;
  }, [cancelledText, messages, pending, streamed]);

  return {
    conversationId,
    messages: visible,
    phase,
    streaming,
    hasStreamedText: streamed.length > 0,
    statusText,
    notice,
    busy,
    draft,
    setDraft,
    serviceLines,
    hasOlder: Boolean(cursor),
    loadingOlder,
    send,
    cancel,
    reset,
    loadOlder,
  };
}
