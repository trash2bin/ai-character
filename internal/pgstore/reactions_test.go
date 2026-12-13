// Интеграционные тесты реакций: только на ответ персонажа, замена, снятие, чтение для контекста.
package pgstore

import (
	"context"
	"errors"
	"testing"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/life"
	"github.com/trash2bin/ai-character/internal/reaction"
)

// диалог из двух реплик: человек спрашивает, персонаж отвечает.
func seedReplies(t *testing.T, store *Store) string {
	t.Helper()
	ctx := context.Background()
	const conversationID = "c1"
	if err := store.CreateConversation(ctx, core.Conversation{ID: conversationID, UserID: "u1"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	for _, message := range []struct {
		seq  int64
		role string
	}{{1, "user"}, {2, "assistant"}} {
		if _, err := store.pool.Exec(ctx,
			"insert into messages (conversation_id, seq, role, parts) values ($1, $2, $3, $4)",
			conversationID, message.seq, message.role, `[{"kind":"text","text":"реплика"}]`); err != nil {
			t.Fatalf("insert message: %v", err)
		}
	}
	return conversationID
}

func TestReactionIsReplacedOnTheSameReply(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedReplies(t, store)
	if err := store.SetReaction(ctx, "c1", "u1", 2, reaction.Love); err != nil {
		t.Fatalf("set reaction: %v", err)
	}
	if err := store.SetReaction(ctx, "c1", "u1", 2, reaction.Fire); err != nil {
		t.Fatalf("replace reaction: %v", err)
	}
	reactions, err := store.Reactions(ctx, "c1", "u1")
	if err != nil {
		t.Fatalf("reactions: %v", err)
	}
	if len(reactions) != 1 || reactions[2] != reaction.Fire {
		t.Fatalf("reactions = %v, want the single replaced one", reactions)
	}
}

func TestReactionOnHumanReplyIsRefused(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedReplies(t, store)
	if err := store.SetReaction(ctx, "c1", "u1", 1, reaction.Love); !errors.Is(err, reaction.ErrNotAllowed) {
		t.Fatalf("reaction on a human reply = %v, want ErrNotAllowed", err)
	}
	if err := store.SetReaction(ctx, "c1", "u1", 99, reaction.Love); !errors.Is(err, reaction.ErrNotAllowed) {
		t.Fatalf("reaction on a missing reply = %v, want ErrNotAllowed", err)
	}
	reactions, err := store.Reactions(ctx, "c1", "u1")
	if err != nil {
		t.Fatalf("reactions: %v", err)
	}
	if len(reactions) != 0 {
		t.Fatalf("refused reactions are stored: %v", reactions)
	}
}

func TestReactionOnMachineEventIsRefused(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedReplies(t, store)
	seq, _, err := store.AppendMachineMessage(ctx, "c1", life.Publication{Text: "на улице дождь", SourceRef: "rain-1"})
	if err != nil {
		t.Fatalf("machine message: %v", err)
	}
	if err := store.SetReaction(ctx, "c1", "u1", seq, reaction.Love); !errors.Is(err, reaction.ErrNotAllowed) {
		t.Fatalf("reaction on a machine event = %v, want ErrNotAllowed", err)
	}
	reactions, err := store.Reactions(ctx, "c1", "u1")
	if err != nil {
		t.Fatalf("reactions: %v", err)
	}
	if len(reactions) != 0 {
		t.Fatalf("reaction on a machine event is stored: %v", reactions)
	}
}

func TestRemovedReactionLeavesNoPill(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedReplies(t, store)
	if err := store.SetReaction(ctx, "c1", "u1", 2, reaction.Laugh); err != nil {
		t.Fatalf("set reaction: %v", err)
	}
	if err := store.DeleteReaction(ctx, "c1", "u1", 2); err != nil {
		t.Fatalf("delete reaction: %v", err)
	}
	reactions, err := store.Reactions(ctx, "c1", "u1")
	if err != nil {
		t.Fatalf("reactions: %v", err)
	}
	if len(reactions) != 0 {
		t.Fatalf("reactions = %v, want none after removal", reactions)
	}
	// повторное снятие ничего не ломает: маршрут отвечает успехом
	if err := store.DeleteReaction(ctx, "c1", "u1", 2); err != nil {
		t.Fatalf("second removal = %v, want no error", err)
	}
}

func TestReactionsGoAwayWithConversation(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	conversationID := seedReplies(t, store)
	if err := store.SetReaction(ctx, conversationID, "u1", 2, reaction.Confused); err != nil {
		t.Fatalf("set reaction: %v", err)
	}
	if err := store.ResetConversation(ctx, "u1", conversationID); err != nil {
		t.Fatalf("reset conversation: %v", err)
	}
	var stored int
	if err := store.pool.QueryRow(ctx, "select count(*) from message_reactions").Scan(&stored); err != nil {
		t.Fatalf("count reactions: %v", err)
	}
	if stored != 0 {
		t.Fatalf("reactions left after the conversation is gone: %d", stored)
	}
}

// чужая реакция не попадает в историю владельца диалога
func TestReactionsAreReadOnlyForTheirOwner(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedConversation(t, store, "c1", 1)
	if err := store.CommitTurn(ctx, core.SessionState{
		ID: "s1", UserID: "u1", ConversationID: "c1", Status: core.StatusSucceeded, CommitSeq: 2,
	}, []core.Message{{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "ага"}}}}); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := store.EnsureUser(ctx, "u2"); err != nil {
		t.Fatalf("user: %v", err)
	}
	if err := store.SetReaction(ctx, "c1", "u2", 2, reaction.Love); err != nil {
		t.Fatalf("set: %v", err)
	}
	own, err := store.Reactions(ctx, "c1", "u1")
	if err != nil {
		t.Fatalf("reactions: %v", err)
	}
	if len(own) != 0 {
		t.Fatalf("foreign reaction is visible: %v", own)
	}
	foreign, err := store.Reactions(ctx, "c1", "u2")
	if err != nil {
		t.Fatalf("reactions: %v", err)
	}
	if foreign[2] != reaction.Love {
		t.Fatalf("own reaction is missing: %v", foreign)
	}
}

// в контекст идёт реакция вместе с текстом реплики: по ней модель понимает, на что её поставили
func TestReactionsForPromptCarryTheReplyText(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedReplies(t, store)
	if _, err := store.pool.Exec(ctx,
		"update messages set parts = $1 where conversation_id = 'c1' and seq = 2",
		`[{"kind":"text","text":"Нина, ты как?"}]`); err != nil {
		t.Fatalf("update reply: %v", err)
	}
	if err := store.SetReaction(ctx, "c1", "u1", 2, reaction.Confused); err != nil {
		t.Fatalf("set reaction: %v", err)
	}
	lines, err := store.ReactionsForPrompt(ctx, "c1", 5)
	if err != nil {
		t.Fatalf("reactions for prompt: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("lines = %v, want one reaction", lines)
	}
	if lines[0].Reply != "Нина, ты как?" || lines[0].Reaction != reaction.Confused {
		t.Fatalf("line = %+v, want the confused reaction on the reply", lines[0])
	}
}

// замена и снятие меняют и контекст: в промпт уходит только действующая реакция
func TestReactionsForPromptFollowTheCurrentState(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedReplies(t, store)
	if err := store.SetReaction(ctx, "c1", "u1", 2, reaction.Love); err != nil {
		t.Fatalf("set reaction: %v", err)
	}
	if err := store.SetReaction(ctx, "c1", "u1", 2, reaction.Confused); err != nil {
		t.Fatalf("replace reaction: %v", err)
	}
	lines, err := store.ReactionsForPrompt(ctx, "c1", 5)
	if err != nil {
		t.Fatalf("reactions for prompt: %v", err)
	}
	if len(lines) != 1 || lines[0].Reaction != reaction.Confused {
		t.Fatalf("lines = %+v, want the single replaced reaction", lines)
	}
	if err := store.DeleteReaction(ctx, "c1", "u1", 2); err != nil {
		t.Fatalf("delete reaction: %v", err)
	}
	lines, err = store.ReactionsForPrompt(ctx, "c1", 5)
	if err != nil {
		t.Fatalf("reactions for prompt: %v", err)
	}
	if len(lines) != 0 {
		t.Fatalf("lines = %+v, want none after removal", lines)
	}
}

// реакция второго человека не попадает в контекст владельца диалога
func TestReactionsForPromptStayWithinTheOwner(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	seedReplies(t, store)
	if err := store.EnsureUser(ctx, "u2"); err != nil {
		t.Fatalf("user: %v", err)
	}
	if err := store.SetReaction(ctx, "c1", "u2", 2, reaction.Fire); err != nil {
		t.Fatalf("set reaction: %v", err)
	}
	lines, err := store.ReactionsForPrompt(ctx, "c1", 5)
	if err != nil {
		t.Fatalf("reactions for prompt: %v", err)
	}
	if len(lines) != 0 {
		t.Fatalf("foreign reaction reached the prompt: %+v", lines)
	}
}
