// Интеграционные тесты хранилища на живой базе: порядок фиксаций, история и учёт.
package pgstore

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/chat"
	"github.com/trash2bin/ai-character/internal/city"
	"github.com/trash2bin/ai-character/internal/dbtest"
	"github.com/trash2bin/ai-character/internal/news"
	"github.com/trash2bin/ai-character/internal/seed"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	budget := core.Budget{MaxTurns: 5, MaxToolCalls: 5}
	return New(dbtest.Pool(t), slog.New(slog.DiscardHandler), budget, core.Budget{MaxTurns: 2, MaxToolCalls: 5})
}

// справочник города из черновика: события жизни ссылаются на места по идентификатору.
func seedCityDraft(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	loaded, err := seed.LoadCity(filepath.Join("..", "..", "docs", "seed", "city.yaml"))
	if err != nil {
		t.Fatalf("load city draft: %v", err)
	}
	sources := make([]news.Source, 0, len(loaded.Sources))
	for _, source := range loaded.Sources {
		sources = append(sources, news.Source{
			ID: source.ID, Name: source.Name, Level: news.Level(source.Level),
			Language: source.Language, URL: source.URL, Active: source.Active,
		})
	}
	if err := s.SaveCityDraft(ctx, loaded.Profile, loaded.Places, sources); err != nil {
		t.Fatalf("save city draft: %v", err)
	}
}

// город обязателен для мест и локальных источников: внешний ключ не даст их сохранить без него.
func seedCity(t *testing.T, s *Store) {
	t.Helper()
	profile := city.Profile{
		Slug: "spb", Name: "Санкт-Петербург", Country: "Россия",
		Timezone: "Europe/Moscow", Language: "ru",
	}
	if err := s.SaveCity(context.Background(), profile); err != nil {
		t.Fatalf("save city: %v", err)
	}
}

func textMessage(role core.Role, text string) core.Message {
	return core.Message{Role: role, Parts: []core.Part{{Kind: "text", Text: text}}}
}

// готовит диалог с одной применённой фиксацией: от неё считаются последующие.
func seedConversation(t *testing.T, s *Store, conversationID string, seq int64) core.SessionState {
	t.Helper()
	ctx := context.Background()
	const userID = "u1"
	if err := s.CreateConversation(ctx, core.Conversation{ID: conversationID, UserID: userID}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	state := core.SessionState{
		ID:             "s-" + conversationID,
		UserID:         userID,
		ConversationID: conversationID,
		// завершённый ход: публикация и сборка контекста считают сессию законченной
		Status:        core.StatusSucceeded,
		CommitSeq:     seq,
		UpdatedAtUnix: time.Now().Unix(),
	}
	if err := s.CommitTurn(ctx, state, []core.Message{textMessage(core.RoleUser, "привет")}); err != nil {
		t.Fatalf("seed commit: %v", err)
	}
	return state
}

func TestCommitTurnWritesStateAndHistory(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	seed := seedConversation(t, s, "c1", 1)

	next := seed
	next.CommitSeq = 2
	next.Turns = 1
	message := textMessage(core.RoleAssistant, "здравствуй")
	if err := s.CommitTurn(ctx, next, []core.Message{message}); err != nil {
		t.Fatalf("commit: %v", err)
	}

	loaded, err := s.LoadState(ctx, seed.ID)
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	if loaded.CommitSeq != 2 || loaded.Turns != 1 {
		t.Fatalf("state after commit = seq %d, turns %d, want 2 and 1", loaded.CommitSeq, loaded.Turns)
	}
	history, err := s.LoadHistory(ctx, "c1")
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(history) != 2 || history[1].Parts[0].Text != "здравствуй" {
		t.Fatalf("history = %+v, want two messages in order", history)
	}
}

func TestCommitTurnRejectsRepeatAndStale(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	seed := seedConversation(t, s, "c2", 5)

	repeat := seed
	repeat.Turns = 99
	if err := s.CommitTurn(ctx, repeat, []core.Message{textMessage(core.RoleAssistant, "повтор")}); err != nil {
		t.Fatalf("repeat commit: %v", err)
	}
	stale := seed
	stale.CommitSeq = 4
	if err := s.CommitTurn(ctx, stale, []core.Message{textMessage(core.RoleAssistant, "отставший")}); err != nil {
		t.Fatalf("stale commit: %v", err)
	}

	loaded, err := s.LoadState(ctx, seed.ID)
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	if loaded.CommitSeq != 5 || loaded.Turns != 0 {
		t.Fatalf("state = seq %d, turns %d, want the seed untouched", loaded.CommitSeq, loaded.Turns)
	}
	history, err := s.LoadHistory(ctx, "c2")
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("history = %d messages, want the single seeded one", len(history))
	}
}

func TestCreateConversationIsIdempotentForOwner(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if err := s.CreateConversation(ctx, core.Conversation{ID: "c3", UserID: "u1"}); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if err := s.CreateConversation(ctx, core.Conversation{ID: "c3", UserID: "u1"}); err != nil {
		t.Fatalf("repeat create: %v", err)
	}
	err := s.CreateConversation(ctx, core.Conversation{ID: "c3", UserID: "u2"})
	if !errors.Is(err, store.ErrConversationOwned) {
		t.Fatalf("foreign create = %v, want ErrConversationOwned", err)
	}
	loaded, err := s.LoadConversation(ctx, "c3")
	if err != nil {
		t.Fatalf("load conversation: %v", err)
	}
	if loaded.UserID != "u1" {
		t.Fatalf("owner = %q, want u1", loaded.UserID)
	}
}

func TestLoadConversationReportsMissing(t *testing.T) {
	s := newStore(t)
	if _, err := s.LoadConversation(context.Background(), "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("load missing = %v, want ErrNotFound", err)
	}
}

func TestUsageRecordsKeepOrder(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Microsecond)
	for i, text := range []string{"first", "second"} {
		err := s.AppendUsage(ctx, store.UsageRecord{
			At:        base.Add(time.Duration(i) * time.Second),
			SessionID: "s-usage",
			Turn:      i + 1,
			Attempt:   1,
			Provider:  "test",
			Model:     "model",
			Usage:     core.Usage{InputTokens: int64(i + 1)},
			Error:     text,
		})
		if err != nil {
			t.Fatalf("append usage %d: %v", i, err)
		}
	}
	records, err := s.LoadUsage(ctx, "s-usage")
	if err != nil {
		t.Fatalf("load usage: %v", err)
	}
	if len(records) != 2 || records[0].Error != "first" || records[1].Usage.InputTokens != 2 {
		t.Fatalf("usage = %+v, want two records in order", records)
	}
}

func TestAppendSessionKeepsSingleResult(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	seedConversation(t, s, "c4", 1)
	record := store.SessionRecord{
		At:     time.Now(),
		ID:     "s-c4",
		UserID: "u1",
		Result: core.SessionResult{Status: core.StatusSucceeded},
	}
	for i := 0; i < 2; i++ {
		if err := s.AppendSession(ctx, record); err != nil {
			t.Fatalf("append session %d: %v", i, err)
		}
	}
	var count int
	if err := s.pool.QueryRow(ctx, "select count(*) from session_results where session_id = $1", "s-c4").Scan(&count); err != nil {
		t.Fatalf("count results: %v", err)
	}
	if count != 1 {
		t.Fatalf("session results = %d, want the single upserted row", count)
	}
}

func TestLatestSessionReturnsNewestCommit(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	seed := seedConversation(t, s, "c5", 1)
	newer := seed
	newer.ID = "s-c5-newer"
	newer.CommitSeq = 7
	newer.UpdatedAtUnix = seed.UpdatedAtUnix + 10
	if err := s.CommitTurn(ctx, newer, nil); err != nil {
		t.Fatalf("commit newer: %v", err)
	}
	latest, err := s.LatestSession(ctx, "c5")
	if err != nil {
		t.Fatalf("latest session: %v", err)
	}
	if latest.ID != "s-c5-newer" {
		t.Fatalf("latest = %q, want s-c5-newer", latest.ID)
	}
}

func TestLoadHistoryPageWalksBackwardsWithoutGaps(t *testing.T) {
	storage := newStore(t)
	ctx := context.Background()
	conversation := core.Conversation{ID: "page-conv", UserID: "page-user"}
	if err := storage.CreateConversation(ctx, conversation); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	for i := 1; i <= 5; i++ {
		if _, err := storage.pool.Exec(ctx, "insert into messages (conversation_id, seq, role, parts) values ($1, $2, $3, $4)",
			conversation.ID, i, "user", `[{"kind":"text","text":"реплика `+strconv.Itoa(i)+`"}]`); err != nil {
			t.Fatalf("insert message: %v", err)
		}
	}

	first, next, err := storage.LoadHistoryPage(ctx, conversation.ID, "", 2)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if len(first) != 2 || next == "" {
		t.Fatalf("first page = %d messages, next %q", len(first), next)
	}
	if text := first[len(first)-1].Message.Parts[0].Text; text != "реплика 5" {
		t.Fatalf("last message of the newest page = %q", text)
	}
	// номера идут подряд: по ним клиент склеивает страницы без догадок
	for i := 1; i < len(first); i++ {
		if first[i].Seq != first[i-1].Seq+1 {
			t.Fatalf("page is not contiguous: %d then %d", first[i-1].Seq, first[i].Seq)
		}
	}

	second, next2, err := storage.LoadHistoryPage(ctx, conversation.ID, next, 2)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if len(second) != 2 || next2 == "" {
		t.Fatalf("second page = %d messages, next %q", len(second), next2)
	}
	third, next3, err := storage.LoadHistoryPage(ctx, conversation.ID, next2, 2)
	if err != nil {
		t.Fatalf("third page: %v", err)
	}
	if len(third) != 1 || next3 != "" {
		t.Fatalf("third page = %d messages, next %q", len(third), next3)
	}

	// ровно две реплики в диалоге: вторая страница полная, но старше ничего нет
	short := core.Conversation{ID: "page-short", UserID: "page-user"}
	if err := storage.CreateConversation(ctx, short); err != nil {
		t.Fatalf("create short conversation: %v", err)
	}
	if err := storage.CommitTurn(ctx, core.SessionState{
		ID: "page-short-session", ConversationID: short.ID, UserID: short.UserID,
		Status: core.StatusSucceeded, CommitSeq: 1, UpdatedAtUnix: time.Now().Unix(),
	}, []core.Message{
		{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: "привет"}}},
		{Role: core.RoleUser, Parts: []core.Part{{Kind: "text", Text: "привет"}}},
	}); err != nil {
		t.Fatalf("commit short history: %v", err)
	}
	_, shortNext, err := storage.LoadHistoryPage(ctx, short.ID, "", 2)
	if err != nil {
		t.Fatalf("short page: %v", err)
	}
	if shortNext != "" {
		t.Fatalf("cursor promised a page that does not exist: %q", shortNext)
	}

	seen := map[string]bool{}
	for _, page := range [][]chat.StoredMessage{first, second, third} {
		for _, stored := range page {
			text := stored.Message.Parts[0].Text
			if seen[text] {
				t.Fatalf("duplicate %q across pages", text)
			}
			seen[text] = true
		}
	}
	if len(seen) != 5 {
		t.Fatalf("pages covered %d messages, want 5", len(seen))
	}

	if _, _, err := storage.LoadHistoryPage(ctx, conversation.ID, "abc", 2); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("bad cursor err = %v", err)
	}
}
