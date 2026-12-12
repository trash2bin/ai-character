// Интеграционные тесты очереди реплик: порядок, атомарный разбор и запись в лог.
package pgstore

import (
	"context"
	"testing"

	"github.com/trash2bin/agentygo/core"
)

func TestQueuedRepliesKeepTheirOrder(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	conversationID := "c-queue"
	if err := store.CreateConversation(ctx, core.Conversation{ID: conversationID, UserID: "u1"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	for _, text := range []string{"первая", "вторая", "третья"} {
		if _, err := store.QueueReply(ctx, conversationID, text); err != nil {
			t.Fatalf("queue %q: %v", text, err)
		}
	}

	pending, err := store.PendingReplies(ctx, conversationID)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if len(pending) != 3 || pending[0].Text != "первая" || pending[2].Text != "третья" {
		t.Fatalf("pending = %v, want the order of sending", pending)
	}
	count, err := store.PendingCount(ctx, conversationID)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 3 {
		t.Fatalf("count = %d, want 3", count)
	}
	queued, err := store.QueuedConversations(ctx)
	if err != nil {
		t.Fatalf("queued conversations: %v", err)
	}
	if len(queued) != 1 || queued[0] != conversationID {
		t.Fatalf("queued = %v, want the conversation with a queue", queued)
	}

	// разбор отдаёт последнюю реплику и оставляет её в очереди до старта хода
	claimed, ok, err := store.ClaimReplies(ctx, conversationID)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if !ok || claimed.Text != "третья" {
		t.Fatalf("claimed = %+v ok = %v, want the last reply", claimed, ok)
	}
	left, err := store.PendingReplies(ctx, conversationID)
	if err != nil {
		t.Fatalf("pending after claim: %v", err)
	}
	if len(left) != 1 || left[0].Text != "третья" {
		t.Fatalf("pending = %v, want only the last reply", left)
	}
	// второй разбор ничего не теряет: реплика всё ещё ждёт своего хода
	again, ok, err := store.ClaimReplies(ctx, conversationID)
	if err != nil {
		t.Fatalf("claim again: %v", err)
	}
	if !ok || again.Text != "третья" {
		t.Fatalf("claimed twice = %+v ok = %v", again, ok)
	}
	if err := store.DropReply(ctx, conversationID, again.ID); err != nil {
		t.Fatalf("drop: %v", err)
	}
	empty, err := store.PendingReplies(ctx, conversationID)
	if err != nil {
		t.Fatalf("pending after drop: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("pending = %v, want an empty queue", empty)
	}
}

func TestQueuedRepliesReachTheLog(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	conversationID := "c-queue-log"
	if err := store.CreateConversation(ctx, core.Conversation{ID: conversationID, UserID: "u1"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	if _, err := store.QueueReply(ctx, conversationID, "одна"); err != nil {
		t.Fatalf("queue: %v", err)
	}
	if _, err := store.QueueReply(ctx, conversationID, "две"); err != nil {
		t.Fatalf("queue: %v", err)
	}
	claimed, ok, err := store.ClaimReplies(ctx, conversationID)
	if err != nil || !ok {
		t.Fatalf("claim: %v ok = %v", err, ok)
	}
	// ранняя реплика уже в логе, последняя ещё ждёт: ход начнётся с неё
	history, err := store.LoadHistory(ctx, conversationID)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 1 || history[0].Parts[0].Text != "одна" {
		t.Fatalf("history = %+v, want the earlier reply in the log", history)
	}
	if claimed.Text != "две" {
		t.Fatalf("claimed = %+v, want the last reply", claimed)
	}
}
