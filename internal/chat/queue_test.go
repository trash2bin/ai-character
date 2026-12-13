// Очередь реплик: принятая во время хода реплика получает ответ следующим ходом.
package chat

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
)

// ход на последнюю реплику и все предыдущие в логе отдельными сообщениями
func TestFlushAnswersQueuedRepliesInOrder(t *testing.T) {
	agentImpl := &fakeAgent{}
	storage := &fakeStore{owner: "u1", pending: []string{"первая", "вторая"}}
	service := newService(agentImpl, storage)

	service.flush(context.Background(), "c1")

	if logged := storage.loggedTexts(); len(logged) != 1 || logged[0] != "первая" {
		t.Fatalf("logged = %v, want the earlier reply in the log", logged)
	}
	if len(agentImpl.started) != 1 || agentImpl.started[0].Text != "вторая" {
		t.Fatalf("started = %+v, want a turn on the last reply", agentImpl.started)
	}
	if pending := storage.pendingTexts(); len(pending) != 0 {
		t.Fatalf("pending = %v, want an empty queue", pending)
	}
}

// последняя реплика ждёт старта хода, поэтому параллельные разборы не отвечают на неё дважды
func TestFlushRunsOncePerConversation(t *testing.T) {
	gate := make(chan struct{})
	agentImpl := &fakeAgent{startGate: gate}
	storage := &fakeStore{owner: "u1", pending: []string{"одна"}}
	service := newService(agentImpl, storage)

	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			service.flush(context.Background(), "c1")
		}()
	}
	// занятый ключ возвращает остальные вызовы сразу: они не должны ждать первый ход
	time.Sleep(50 * time.Millisecond)
	close(gate)
	group.Wait()

	if started := agentImpl.starts(); started != 1 {
		t.Fatalf("started = %d, want a single turn for the queued reply", started)
	}
}

// занятый диалог очередь не разбирает: ход начнётся, когда освободится
func TestFlushKeepsQueueWhileBusy(t *testing.T) {
	agentImpl := &fakeAgent{}
	storage := &fakeStore{owner: "u1", pending: []string{"одна"}}
	service := newService(agentImpl, storage)
	service.Busy.Enter("c1")

	service.flush(context.Background(), "c1")

	if pending := storage.pendingTexts(); len(pending) != 1 || agentImpl.starts() != 0 {
		t.Fatalf("pending = %v, started = %d, want the reply to wait", pending, agentImpl.starts())
	}
}

// отказ старта возвращает реплику в очередь, а не теряет её
func TestFlushRequeuesWhenTurnIsNotStarted(t *testing.T) {
	storage := &fakeStore{owner: "u1", pending: []string{"одна"}}
	service := newService(&fakeAgent{startErr: errors.New("провайдер недоступен")}, storage)

	service.flush(context.Background(), "c1")

	if pending := storage.pendingTexts(); len(pending) != 1 || pending[0] != "одна" {
		t.Fatalf("pending = %v, want the reply back in the queue", pending)
	}
}

// обход отвечает на реплику, оставшуюся в очереди после перезапуска
func TestRunQueueAnswersForgottenReplies(t *testing.T) {
	agentImpl := &fakeAgent{}
	storage := &fakeStore{owner: "u1", pending: []string{"одна"}}
	service := newService(agentImpl, storage)
	service.QueueTick = 10 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go service.RunQueue(ctx)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if agentImpl.starts() == 1 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("queued reply was not answered by the sweep")
}

// занятый диалог реплику не теряет: она ждёт ответа и уходит в лог со стартом хода
func TestQueuedReplyIsAnsweredAfterTheBusyFlagDrops(t *testing.T) {
	storage := &fakeStore{owner: "u1"}
	agentImpl := &fakeAgent{}
	service := newService(agentImpl, storage)

	service.Busy.Enter("c1")
	turn, err := service.Send(context.Background(), "u1", "c1", "да ладно, лучше расскажи про погоду")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if !turn.Queued {
		t.Fatalf("turn = %+v, want a queued reply", turn)
	}
	if agentImpl.starts() != 0 {
		t.Fatalf("started = %d, want no turn while the dialog is busy", agentImpl.starts())
	}

	service.Busy.Leave("c1")
	service.flush(context.Background(), "c1")

	if agentImpl.starts() != 1 {
		t.Fatalf("started = %d, want the queued reply answered once", agentImpl.starts())
	}
}

// состояние диалога сообщает число ждущих реплик
func TestStateCountsQueuedReplies(t *testing.T) {
	storage := &fakeStore{owner: "u1", pending: []string{"одна", "две"}}
	service := newService(&fakeAgent{}, storage)

	state, err := service.State(context.Background(), "u1", "c1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state.Queued != 2 {
		t.Fatalf("queued = %d, want 2", state.Queued)
	}
}

// история показывает ждущие реплики, не выдавая их за записанные в лог
func TestHistoryShowsQueuedReplies(t *testing.T) {
	storage := &fakeStore{
		owner:   "u1",
		pending: []string{"одна"},
		history: []core.Message{{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "привет"}}}},
	}
	service := newService(&fakeAgent{}, storage)

	page, err := service.History(context.Background(), "u1", "c1", "", 20)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(page.Messages) != 1 || len(page.Queued) != 1 || page.Queued[0] != "одна" {
		t.Fatalf("page = %+v, want one message and one queued reply", page)
	}
}
