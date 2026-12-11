package chat

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/agent"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/busy"
)

type fakeAgent struct {
	mu       sync.Mutex
	started  []core.StartRequest
	stopped  []string
	startErr error
	stopErr  error
	events   []core.Event
}

func (f *fakeAgent) Start(_ context.Context, request core.StartRequest) (agent.Session, error) {
	if f.startErr != nil {
		return agent.Session{}, f.startErr
	}
	f.mu.Lock()
	f.started = append(f.started, request)
	events := f.events
	f.mu.Unlock()
	channel := make(chan core.Event, len(events))
	for _, event := range events {
		channel <- event
	}
	close(channel)
	return agent.Session{ID: "s-" + request.ConversationID, ConversationID: request.ConversationID, Events: channel}, nil
}

func (f *fakeAgent) Stop(_ context.Context, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, sessionID)
	return f.stopErr
}

type fakeStore struct {
	conversations []core.Conversation
	history       []core.Message
	createErr     error
	owner         string
	latest        core.SessionState
	latestErr     error
}

func (f *fakeStore) LoadConversation(_ context.Context, conversationID string) (core.Conversation, error) {
	if f.owner == "" || conversationID != "c1" {
		return core.Conversation{}, store.ErrNotFound
	}
	return core.Conversation{ID: conversationID, UserID: f.owner}, nil
}

func (f *fakeStore) LoadHistoryPage(_ context.Context, _ string, _ string, _ int) ([]StoredMessage, string, error) {
	stored := make([]StoredMessage, 0, len(f.history))
	for index, message := range f.history {
		stored = append(stored, StoredMessage{Seq: int64(index + 1), Message: message})
	}
	return stored, "", nil
}

func (f *fakeStore) LatestSession(_ context.Context, _ string) (core.SessionState, error) {
	if f.latestErr != nil {
		return core.SessionState{}, f.latestErr
	}
	return f.latest, nil
}

func (f *fakeStore) SaveSessionProfile(_ context.Context, _ string, _ string, _ int) error {
	return nil
}

func (f *fakeStore) EnsureOpening(_ context.Context, _ string, text string) (StoredMessage, error) {
	return StoredMessage{Seq: 1, Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: text}}}}, nil
}

func (f *fakeStore) CreateConversation(_ context.Context, conversation core.Conversation) error {
	if f.createErr != nil {
		return f.createErr
	}
	if f.owner != "" && f.owner != conversation.UserID {
		return store.ErrConversationOwned
	}
	f.conversations = append(f.conversations, conversation)
	return nil
}

func (f *fakeStore) LoadHistory(_ context.Context, _ string) ([]core.Message, error) {
	return f.history, nil
}

func newService(agentImpl Agent, storage Store) *Service {
	return &Service{
		Agent:      agentImpl,
		Store:      storage,
		Busy:       busy.New(),
		Log:        slog.New(slog.DiscardHandler),
		Front:      "test",
		BufferSize: 10,
		Retention:  time.Minute,
	}
}

func TestSendRejectsBadRequests(t *testing.T) {
	service := newService(&fakeAgent{}, &fakeStore{})
	cases := map[string]struct{ user, conversation, text string }{
		"no user":         {"", "c1", "hi"},
		"no conversation": {"u1", "", "hi"},
		"empty text":      {"u1", "c1", "   "},
	}
	for label, testCase := range cases {
		_, err := service.Send(context.Background(), testCase.user, testCase.conversation, testCase.text)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("%s: err = %v", label, err)
		}
	}
}

func TestSendRefusesBusyConversation(t *testing.T) {
	agentImpl := &fakeAgent{}
	service := newService(agentImpl, &fakeStore{})
	service.Busy.Enter("c1")

	if _, err := service.Send(context.Background(), "u1", "c1", "hi"); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v", err)
	}
	if len(agentImpl.started) != 0 {
		t.Fatal("session started for a busy conversation")
	}
}

func TestSendMapsActiveSessionToBusy(t *testing.T) {
	service := newService(&fakeAgent{startErr: agent.ErrActiveSession}, &fakeStore{})
	if _, err := service.Send(context.Background(), "u1", "c1", "hi"); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v", err)
	}
}

func TestSendHidesForeignConversation(t *testing.T) {
	service := newService(&fakeAgent{}, &fakeStore{createErr: store.ErrConversationOwned})
	if _, err := service.Send(context.Background(), "u1", "c1", "hi"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestSendStreamsEventsAndKeepsOrder(t *testing.T) {
	agentImpl := &fakeAgent{events: []core.Event{
		{Kind: core.EventStatus, Text: "thinking"},
		{Kind: core.EventText, Text: "привет"},
		{Kind: core.EventCompleted},
	}}
	service := newService(agentImpl, &fakeStore{})

	turn, err := service.Send(context.Background(), "u1", "c1", "здравствуй")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if turn.SessionID != "s-c1" || turn.ConversationID != "c1" {
		t.Fatalf("turn = %+v", turn)
	}

	// ход идёт в горутине, поэтому ждём, пока поток закроется
	var replay []Event
	deadline := time.Now().Add(2 * time.Second)
	for {
		var sub *Subscriber
		var reset bool
		var err error
		replay, sub, reset, err = service.Subscribe(turn.SessionID, 0)
		if err != nil {
			t.Fatalf("subscribe: %v", err)
		}
		if sub == nil {
			if reset {
				t.Fatal("finished turn asked for a reset")
			}
			break
		}
		sub.Close()
		if time.Now().After(deadline) {
			t.Fatal("stream never closed")
		}
		time.Sleep(time.Millisecond)
	}
	if len(replay) != 3 || replay[0].ID != 1 || replay[2].Data.Kind != core.EventCompleted {
		t.Fatalf("replay = %+v", replay)
	}
	if len(agentImpl.started) != 1 || agentImpl.started[0].Text != "здравствуй" {
		t.Fatalf("start request = %+v", agentImpl.started)
	}
}

func TestSubscribeRejectsUnknownSession(t *testing.T) {
	service := newService(&fakeAgent{}, &fakeStore{})
	if _, _, _, err := service.Subscribe("nope", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestCancelChecksOwner(t *testing.T) {
	agentImpl := &fakeAgent{}
	service := newService(agentImpl, &fakeStore{})
	if _, err := service.Send(context.Background(), "u1", "c1", "hi"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := service.Cancel(context.Background(), "u2", "s-c1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign cancel err = %v", err)
	}
	if len(agentImpl.stopped) != 0 {
		t.Fatal("foreign cancel reached the agent")
	}
	if err := service.Cancel(context.Background(), "u1", "s-c1"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if len(agentImpl.stopped) != 1 {
		t.Fatalf("stopped = %v", agentImpl.stopped)
	}
}

func TestFinalTextTakesLastAssistantMessage(t *testing.T) {
	storage := &fakeStore{history: []core.Message{
		{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: "вопрос"}}},
		{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "старый"}}},
		{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "новый"}}},
	}}
	service := newService(&fakeAgent{}, storage)
	if _, err := service.Send(context.Background(), "u1", "c1", "hi"); err != nil {
		t.Fatalf("send: %v", err)
	}
	text, err := service.FinalText(context.Background(), "s-c1")
	if err != nil {
		t.Fatalf("final text: %v", err)
	}
	if text != "новый" {
		t.Fatalf("text = %q", text)
	}
}

// closingSubscriber оставляет соединение, но не отменяет ход: события продолжают копиться в буфере.
func TestClosingSubscriberDoesNotStopTurn(t *testing.T) {
	release := make(chan struct{})
	agentImpl := &fakeAgent{events: []core.Event{
		{Kind: core.EventText, Text: "раз"},
		{Kind: core.EventText, Text: "два"},
		{Kind: core.EventCompleted},
	}}
	service := newService(agentImpl, &fakeStore{})
	turn, err := service.Send(context.Background(), "u-1", "c1", "hi")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	_, sub, _, err := service.Subscribe(turn.SessionID, 0)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	if sub != nil {
		sub.Close()
	}
	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for {
		replay, live, _, err := service.Subscribe(turn.SessionID, 0)
		if err != nil {
			t.Fatalf("subscribe: %v", err)
		}
		if live == nil && len(replay) == 3 {
			return
		}
		if live != nil {
			live.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("turn did not finish after the subscriber left: %d events", len(replay))
		}
		time.Sleep(time.Millisecond)
	}
}

func TestHistorySkipsServiceMessages(t *testing.T) {
	storage := &fakeStore{owner: "u1", history: []core.Message{
		{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: "вопрос"}}},
		{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "tool_call", ToolCall: &core.ToolCall{Name: "search"}}}},
		{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "ответ"}}},
	}}
	service := newService(&fakeAgent{}, storage)

	page, err := service.History(context.Background(), "u1", "c1", "", 0)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(page.Messages) != 2 || page.Messages[0].Text != "вопрос" || page.Messages[1].Text != "ответ" {
		t.Fatalf("page = %+v", page)
	}
}

func TestHistoryHidesForeignConversation(t *testing.T) {
	storage := &fakeStore{owner: "u1"}
	service := newService(&fakeAgent{}, storage)
	if _, err := service.History(context.Background(), "u2", "c1", "", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if _, err := service.History(context.Background(), "u1", "c-missing", "", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing conversation err = %v", err)
	}
	if _, err := service.History(context.Background(), "u1", "c1", "abc", 0); !errors.Is(err, ErrValidation) {
		t.Fatalf("bad cursor err = %v", err)
	}
}

func TestStateTellsLatestSessionAndBusy(t *testing.T) {
	storage := &fakeStore{owner: "u1", latest: core.SessionState{ID: "s-1", Status: core.StatusRunning}}
	service := newService(&fakeAgent{}, storage)
	service.Busy.Enter("c1")

	state, err := service.State(context.Background(), "u1", "c1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state.SessionID != "s-1" || state.Status != "running" || !state.Busy {
		t.Fatalf("state = %+v", state)
	}

	storage.latestErr = store.ErrNotFound
	state, err = service.State(context.Background(), "u1", "c1")
	if err != nil {
		t.Fatalf("state without session: %v", err)
	}
	if state.SessionID != "" || state.Busy != true {
		t.Fatalf("state = %+v", state)
	}
}

type blockingCompaction struct {
	entered chan string
	release chan struct{}
}

func (b *blockingCompaction) Await(context.Context, string) error { return nil }

func (b *blockingCompaction) AfterSession(_ context.Context, conversationID string) {
	b.entered <- conversationID
	<-b.release
}

// ответ доставляется до сжатия: клиент не ждёт вложенный прогон
func TestSessionCompletionDoesNotWaitForCompaction(t *testing.T) {
	agentImpl := &fakeAgent{events: []core.Event{
		{Kind: core.EventCompleted, Text: "готово"},
	}}
	service := newService(agentImpl, &fakeStore{})
	compaction := &blockingCompaction{entered: make(chan string, 1), release: make(chan struct{})}
	service.Compaction = compaction
	turn, err := service.Send(context.Background(), "u1", "c1", "hi")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	select {
	case conversationID := <-compaction.entered:
		if conversationID != turn.ConversationID {
			t.Fatalf("compaction started for %q", conversationID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("compaction did not start after the turn")
	}
	// сжатие ещё держится, а поток уже закрыт и итоговое событие получено
	events, _, _, err := service.Subscribe(turn.SessionID, 0)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	if len(events) == 0 || events[len(events)-1].Data.Kind != core.EventCompleted {
		t.Fatalf("events = %+v", events)
	}
	close(compaction.release)
}

// реплика во время сжатия ждёт его завершения, а не отклоняется
func TestSendWaitsForRunningCompaction(t *testing.T) {
	service := newService(&fakeAgent{}, &fakeStore{owner: "u1"})
	service.Compaction = &slowCompaction{released: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := service.Send(context.Background(), "u1", "c1", "hi")
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("send returned before compaction finished: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	service.Compaction.(*slowCompaction).release()
	if err := <-done; err != nil {
		t.Fatalf("send: %v", err)
	}
}

type slowCompaction struct {
	released chan struct{}
	once     sync.Once
}

func (s *slowCompaction) Await(ctx context.Context, _ string) error {
	select {
	case <-s.released:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *slowCompaction) AfterSession(context.Context, string) {}

func (s *slowCompaction) release() { s.once.Do(func() { close(s.released) }) }
