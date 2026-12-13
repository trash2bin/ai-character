// Очередь реплик: принятая во время хода реплика ждёт ответа и получает его следующим ходом.
package chat

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// интервал обхода очередей: реплика, забытая перезапуском, получает ответ без обращения клиента.
const QueueInterval = 5 * time.Second

// сколько даётся на разбор очереди: запись в лог и старт хода не должны висеть вечно.
const flushTimeout = time.Minute

// разбор очереди идёт по диалогу в одном экземпляре: последняя реплика остаётся в таблице до старта хода,
// и второй разбор забрал бы её же. Занятый ключ пропускает вызов, а не ставит его в ожидание.
type flushLocks struct {
	mu      sync.Mutex
	entries map[string]*flushLock
}

type flushLock struct {
	m     sync.Mutex
	users int
}

func (l *flushLocks) try(key string) (func(), bool) {
	l.mu.Lock()
	if l.entries == nil {
		l.entries = make(map[string]*flushLock)
	}
	entry, ok := l.entries[key]
	if !ok {
		entry = &flushLock{}
		l.entries[key] = entry
	}
	entry.users++
	l.mu.Unlock()
	if !entry.m.TryLock() {
		l.release(key, entry)
		return nil, false
	}
	return func() {
		entry.m.Unlock()
		l.release(key, entry)
	}, true
}

// ключ живёт, пока на него есть хоть одна ссылка: иначе новый владелец вошёл бы рядом с прежним
func (l *flushLocks) release(key string, entry *flushLock) {
	l.mu.Lock()
	entry.users--
	if entry.users == 0 {
		delete(l.entries, key)
	}
	l.mu.Unlock()
}

// ставит реплику в очередь диалога: она видна клиенту, но в лог пока не попала.
func (s *Service) enqueue(ctx context.Context, conversationID, text string) (Turn, error) {
	if _, err := s.Store.QueueReply(ctx, conversationID, text); err != nil {
		return Turn{}, fmt.Errorf("queue reply: %w", err)
	}
	s.Log.Info("reply queued", "conversation_id", conversationID, "text_bytes", len(text))
	return Turn{ConversationID: conversationID, Queued: true}, nil
}

// разбирает очередь: накопленные реплики уходят в лог отдельными сообщениями,
// последняя становится ходом, а модель видит все.
func (s *Service) flush(ctx context.Context, conversationID string) {
	release, ok := s.flushes.try(conversationID)
	if !ok {
		return
	}
	defer release()
	if s.busy(conversationID) {
		return
	}
	ctx, cancel := context.WithTimeout(background(ctx), flushTimeout)
	defer cancel()
	replies, err := s.Store.ClaimReplies(ctx, conversationID)
	if err != nil {
		s.Log.Warn("pending replies are not read", "conversation_id", conversationID, "error", err)
		return
	}
	if len(replies) == 0 {
		return
	}
	// ранние реплики уже в логе, последняя становится ходом
	reply := replies[len(replies)-1]
	conversation, err := s.Store.LoadConversation(ctx, conversationID)
	if err != nil {
		s.Log.Warn("conversation of queued replies is not read", "conversation_id", conversationID, "error", err)
		return
	}
	// подготовка идёт до записи реплик: событие жизни должно стоять в логе раньше них
	if err := s.prepare(ctx, conversationID); err != nil {
		s.Log.Warn("queued turn is not prepared", "conversation_id", conversationID, "error", err)
		return
	}
	if _, err := s.start(ctx, conversation.UserID, conversationID, reply.Text); err != nil {
		// реплика остаётся в очереди: следующий разбор начнёт с неё
		s.Log.Warn("queued turn is not started", "conversation_id", conversationID, "error", err)
		return
	}
	if err := s.Store.DropReply(ctx, conversationID, reply.ID); err != nil {
		s.Log.Error("answered reply stays in the queue", "conversation_id", conversationID, "error", err)
	}
}

// обходит диалоги с очередью: так реплика переживает перезапуск и ожидание вложенного прогона.
func (s *Service) RunQueue(ctx context.Context) {
	ticker := time.NewTicker(s.queueInterval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.flushQueues(ctx)
		}
	}
}

func (s *Service) flushQueues(ctx context.Context) {
	ids, err := s.Store.QueuedConversations(ctx)
	if err != nil {
		s.Log.Warn("queues are not listed", "error", err)
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		s.flush(ctx, id)
	}
}

func (s *Service) queueInterval() time.Duration {
	if s.QueueTick <= 0 {
		return QueueInterval
	}
	return s.QueueTick
}

// число реплик в очереди: клиент показывает его в состоянии диалога.
func (s *Service) queuedCount(ctx context.Context, conversationID string) int {
	count, err := s.Store.PendingCount(ctx, conversationID)
	if err != nil {
		s.Log.Warn("pending replies are not counted", "conversation_id", conversationID, "error", err)
		return 0
	}
	return count
}

// отвязанный контекст с пределом времени: отмена запроса не уносит разбор очереди.
func background(ctx context.Context) context.Context {
	return context.WithoutCancel(ctx)
}
