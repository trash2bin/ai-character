// Интеграционные тесты канона жизни: сид идемпотентен, событие правится, источник сообщения уникален.
package pgstore

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/life"
	"github.com/trash2bin/ai-character/internal/seed"
)

func loadLifeSeed(t *testing.T) life.Snapshot {
	t.Helper()
	snapshot, err := seed.LoadLife(filepath.Join("..", "..", "docs", "seed", "life.yaml"))
	if err != nil {
		t.Fatalf("load life seed: %v", err)
	}
	return snapshot
}

func TestLifeSeedIsIdempotent(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	snapshot := loadLifeSeed(t)

	if err := store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before, err := store.q.ListActiveLifeEvents(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if err := store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("seed again: %v", err)
	}
	after, err := store.q.ListActiveLifeEvents(ctx)
	if err != nil {
		t.Fatalf("list again: %v", err)
	}
	if len(before) != len(after) || len(after) != len(snapshot.Events) {
		t.Fatalf("events before %d, after %d, seed %d", len(before), len(after), len(snapshot.Events))
	}
}

func TestLifeEventEditKeepsIdentity(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	snapshot := loadLifeSeed(t)
	if err := store.SaveLife(ctx, snapshot); err != nil {
		t.Fatalf("seed: %v", err)
	}
	edited := snapshot
	edited.Events = append([]life.Event(nil), snapshot.Events...)
	edited.Events[0].Text = "новый текст события"
	edited.Events[0].Active = false
	if err := store.SaveLife(ctx, edited); err != nil {
		t.Fatalf("edit: %v", err)
	}
	rows, err := store.q.ListActiveLifeEvents(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, row := range rows {
		if row.ID == edited.Events[0].ID {
			t.Fatalf("disabled event %s still scheduled", row.ID)
		}
	}
	if len(rows) != len(snapshot.Events)-1 {
		t.Fatalf("scheduled events = %d, want %d", len(rows), len(snapshot.Events)-1)
	}
}

func TestMachineMessageSourceIsUnique(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	conversationID := "conv-life"
	state := seedConversation(t, store, conversationID, 0)
	if err := store.CommitTurn(ctx, state, []core.Message{textMessage(core.RoleUser, "привет")}); err != nil {
		t.Fatalf("commit: %v", err)
	}
	insert := func() error {
		_, err := store.pool.Exec(ctx,
			`insert into messages (conversation_id, seq, role, parts, source, source_ref)
			 values ($1, (select coalesce(max(seq), 0) + 1 from messages where conversation_id = $1), 'assistant', '[]'::jsonb, 'machine', 'event-1')`,
			conversationID)
		return err
	}
	if err := insert(); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if err := insert(); err == nil {
		t.Fatal("second insert of the same source_ref accepted")
	}
}
