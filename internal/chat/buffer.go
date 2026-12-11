// Кольцевой буфер событий сессии: монотонные идентификаторы, догон по последнему известному и рассылка подписчикам.
package chat

import (
	"sync"

	"github.com/trash2bin/agentygo/core"
)

// событие потока с идентификатором, который клиент присылает при переподключении.
type Event struct {
	ID   uint64     `json:"id"`
	Data core.Event `json:"data"`
}

// получает живые события; закрытый канал означает, что поток больше ничего не пришлёт.
type Subscriber struct {
	buf *buffer
	ch  chan Event

	mu  sync.Mutex
	gap bool
}

func (s *Subscriber) Events() <-chan Event { return s.ch }

// сообщает, что подписчик отстал и пропуск восстановить нельзя.
func (s *Subscriber) Gapped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gap
}

func (s *Subscriber) Close() {
	s.buf.unsubscribe(s)
}

type buffer struct {
	mu     sync.Mutex
	size   int
	events []Event
	nextID uint64
	subs   map[*Subscriber]struct{}
	closed bool
}

func newBuffer(size int) *buffer {
	if size <= 0 {
		size = BufferSize
	}
	return &buffer{size: size, nextID: 1, subs: map[*Subscriber]struct{}{}}
}

func (b *buffer) publish(event core.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	item := Event{ID: b.nextID, Data: event}
	b.nextID++
	b.events = append(b.events, item)
	if len(b.events) > b.size {
		b.events = b.events[len(b.events)-b.size:]
	}
	for sub := range b.subs {
		select {
		case sub.ch <- item:
		default:
			sub.mu.Lock()
			sub.gap = true
			sub.mu.Unlock()
			delete(b.subs, sub)
			close(sub.ch)
		}
	}
}

// отдаёт пропущенное и живые события; reset означает, что пропуск восстановить нельзя.
func (b *buffer) subscribe(after uint64) (replay []Event, sub *Subscriber, reset bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if after > 0 && (after+1 < b.firstID() || after >= b.nextID) {
		reset = true
		after = b.nextID
	}
	for _, item := range b.events {
		if item.ID > after {
			replay = append(replay, item)
		}
	}
	if b.closed {
		return replay, nil, reset
	}
	sub = &Subscriber{buf: b, ch: make(chan Event, subscriberQueue)}
	b.subs[sub] = struct{}{}
	return replay, sub, reset
}

func (b *buffer) firstID() uint64 {
	if len(b.events) == 0 {
		return b.nextID
	}
	return b.events[0].ID
}

func (b *buffer) unsubscribe(sub *Subscriber) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subs[sub]; ok {
		delete(b.subs, sub)
		close(sub.ch)
	}
}

// сообщает, что поток сессии завершён: буфер живёт ещё retention, но ход уже кончился
func (b *buffer) finished() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func (b *buffer) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for sub := range b.subs {
		delete(b.subs, sub)
		close(sub.ch)
	}
}
