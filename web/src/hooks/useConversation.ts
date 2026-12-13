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

// реплика с номером из истории: только на неё ставится реакция
export type SavedMessage = Message & { pending: false };
// пузырь потока, остановленного ответа или ждущей реплики: номера в истории у него нет
export type PendingMessage = Message & { pending: true };
export type ShownMessage = SavedMessage | PendingMessage;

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

// очередь сервера авторитетнее, но своя реплика не исчезает, пока сервер её не записал
function reconcileQueue(local: string[], server: string[], messages: Message[]): string[] {
  const seen = new Map<string, number>();
  for (const text of server) seen.set(text, (seen.get(text) ?? 0) + 1);
  for (const message of messages) {
    if (message.role === 'user') seen.set(message.text, (seen.get(message.text) ?? 0) + 1);
  }
  const kept: string[] = [];
  for (const text of local) {
    const left = seen.get(text) ?? 0;
    if (left > 0) seen.set(text, left - 1);
    else kept.push(text);
  }
  return [...server, ...kept];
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
  const [turn, setTurn] = useState(0);
  const [notice, setNotice] = useState<Notice | null>(null);
  const [sessionId, setSessionId] = useState('');
  const healedRef = useRef(false);
  const [busy, setBusy] = useState(false);
  const [cursor, setCursor] = useState<string | undefined>();
  // реплики, ждущие ответа: сервер отдаёт их в истории и в состоянии диалога
  const [queued, setQueued] = useState<string[]>([]);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [draft, setDraftState] = useState(() => readStore(draftKey) ?? '');
  const streaming = phase === 'sending' || phase === 'waiting' || phase === 'generating';

  const streamRef = useRef<SessionStream | null>(null);
  const streamedRef = useRef('');
  // поле ввода читается из ссылки: иначе каждый символ пересоздавал бы поток
  const draftRef = useRef(draft);
  // текст последней отправленной реплики: при сбое он возвращается в поле ввода
  const lastSentRef = useRef('');
  const finishedRef = useRef(false);
  const reconnectRef = useRef(0);
  const frameRef = useRef(0);
  // поток следующего хода подхватывается из settle, а он объявлен раньше attach
  const attachRef = useRef<(session: string, after?: string) => void>(() => undefined);
  const sessionRef = useRef('');

  const setDraft = useCallback((value: string) => {
    draftRef.current = value;
    setDraftState(value);
    writeStore(draftKey, value);
  }, []);

  // начатое человеком не затирается: текст возвращается только в пустое поле
  const restoreDraft = useCallback(() => {
    if (draftRef.current !== '' || lastSentRef.current === '') return;
    setDraft(lastSentRef.current);
  }, [setDraft]);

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

  // история знает очередь точнее клиента: своя копия нужна только до первого ответа сервера
  const refreshLatest = useCallback(async (): Promise<Page> => {
    const page = await loadPage(conversationId);
    setMessages((current) => mergePages(current, page.messages));
    setCursor((current) => current ?? page.next_cursor);
    setQueued((local) => reconcileQueue(local, page.queued ?? [], page.messages));
    return page;
  }, [conversationId]);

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
    const answer = streamedRef.current.trim();
    // история авторитетнее потока: её ответ покрывает накопленное, иначе рядом остаётся обрезанный дубль
    const lastAnswer = [...(page?.messages ?? [])].reverse().find((item) => item.role === 'assistant');
    const covered = lastAnswer?.text.trim().endsWith(answer) ?? false;
    if (answer === '' || covered) {
      streamedRef.current = '';
      setStreamed('');
    }
    setStatusText('');
    setTurn((current) => current + 1);
    setPhase((current) => (current === 'cancelled' || current === 'failed' ? current : 'idle'));
    // на накопленную очередь сервер уже начал следующий ход: клиент подхватывает его
    const state = await loadState(conversationId).catch(() => null);
    if (state?.status === 'running' && state.session_id) attachRef.current(state.session_id);
  }, [conversationId, refreshLatest]);

  const attach = useCallback(
    (session: string, after?: string) => {
      detach();
      finishedRef.current = false;
      setSessionId(session);
      sessionRef.current = session;
      // буфер отдаёт только кадры после Last-Event-ID: при догоне накопленный текст остаётся
      if (!after) {
        setStreamed('');
        streamedRef.current = '';
      }
      setStatusText('');
      setPhase('waiting');
      const stream = new SessionStream(
        session,
        {
          onFrame: (frame) => {
            const event = decodeEvent(frame);
            if (!event) return;
            if (event.kind === 'reset') {
              // транспорт пересобирает ответ с начала: прежний текст ему больше не продолжение
              pushStreamed('');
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
              restoreDraft();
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
            // ответа так и не было: реплика возвращается в поле ввода
            if (streamedRef.current === '') restoreDraft();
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
            if (streamedRef.current === '') restoreDraft();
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
    [detach, pushStreamed, refreshLatest, restoreDraft, settle],
  );

  useEffect(() => {
    attachRef.current = attach;
  }, [attach]);

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const state = await loadState(conversationId);
        const page = await loadPage(conversationId);
        if (cancelled) return;
        setMessages(page.messages);
        setCursor(page.next_cursor);
        setQueued(page.queued ?? []);
        setBusy(state.busy);
        if (state.status === 'running' && state.session_id) {
          attach(state.session_id);
          return;
        }
        setPhase(state.busy || (page.queued?.length ?? 0) > 0 ? 'busy' : 'idle');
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

  // занятость и очередь снимаются сами: сервер начинает ход, когда освободится
  useEffect(() => {
    if (!busy && queued.length === 0) return;
    const timer = setInterval(() => {
      void loadState(conversationId)
        .then((state) => {
          setBusy(state.busy);
          // уже подключённый поток не переподключается: иначе текст набирается заново
          if (state.status === 'running' && state.session_id && state.session_id !== sessionRef.current) {
            attach(state.session_id);
            return;
          }
          if (state.queued === 0 && !state.busy) {
            void refreshLatest().catch(() => undefined);
            setPhase((current) => (current === 'busy' ? 'idle' : current));
          }
        })
        .catch(() => undefined);
    }, busyPoll);
    return () => clearInterval(timer);
  }, [attach, busy, conversationId, queued.length, refreshLatest]);

  // реплика принимается в любой момент: занятый диалог ставит её в очередь
  const send = useCallback(
    async (text: string) => {
      const trimmed = text.trim();
      if (!trimmed) return;
      lastSentRef.current = trimmed;
      reconnectRef.current = 0;
      setCancelledText('');
      setServiceLines([]);
      setNotice(null);
      setDraft('');
      setQueued((current) => [...current, trimmed]);
      if (!streaming) setPhase('sending');
      try {
        const turn = await sendMessage(conversationId, trimmed);
        await refreshLatest();
        if (turn.queued) {
          // хода ещё нет: очередь ждёт, пока закончится текущая работа
          if (!streaming) setPhase(busy ? 'busy' : 'idle');
          return;
        }
        if (turn.session_id) attach(turn.session_id);
      } catch (error) {
        const api = error instanceof ApiError ? error : null;
        setNotice({ text: api?.message ?? 'реплика не отправилась', requestId: api?.requestId ?? '' });
        setQueued((current) => current.slice(0, -1));
        restoreDraft();
        if (!streaming) setPhase('failed');
      }
    },
    [attach, busy, conversationId, refreshLatest, restoreDraft, setDraft, streaming],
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
    setQueued([]);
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

  // сохранённые реплики не меняются: пузыри истории не перерисовываются на каждый кусок текста
  const saved = useMemo<SavedMessage[]>(
    () => messages.map((message) => ({ ...message, pending: false })),
    [messages],
  );

  const visible = useMemo(() => {
    const last = messages[messages.length - 1];
    const nextSeq = (last?.seq ?? 0) + 1;
    // номера ниже синтетические: они держат порядок и ключ, в API такой номер не уходит
    const replySeq = nextSeq + 0.5;
    const shown: ShownMessage[] = [...saved];
    const answerShown = streamed && !(last?.role === 'assistant' && last.text === streamed);
    if (answerShown) {
      // история авторитетнее потока: уже сохранённый ответ не показывается вторым
      shown.push({ seq: replySeq, role: 'assistant', text: streamed, pending: true });
    } else if (cancelledText && last?.text !== cancelledText) {
      shown.push({ seq: replySeq, role: 'assistant', text: cancelledText, pending: true });
    }
    // ждущие ответа реплики стоят после ответа: сервер пишет их в лог после хода
    queued.forEach((text, index) => {
      shown.push({ seq: nextSeq + index, role: 'user', text, pending: true });
    });
    return shown;
  }, [cancelledText, messages, queued, saved, streamed]);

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
    turn,
    hasOlder: Boolean(cursor),
    loadingOlder,
    send,
    cancel,
    reset,
    loadOlder,
    refreshLatest,
  };
}
