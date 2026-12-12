// Интеграционные тесты канона: сид идемпотентен, версии растут только при изменении, друзья архивируются.
package pgstore

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/store"

	"github.com/trash2bin/ai-character/internal/character"
	"github.com/trash2bin/ai-character/internal/seed"
)

// сид читается из репозитория: тест проверяет и загрузчик, и сам черновик канона.
func loadSeed(t *testing.T) character.Snapshot {
	t.Helper()
	snapshot, err := seed.LoadCharacter(
		filepath.Join("..", "..", "docs", "seed", "character.yaml"),
		filepath.Join("..", "..", "docs", "seed", "topics.yaml"),
	)
	if err != nil {
		t.Fatalf("load seed: %v", err)
	}
	return snapshot
}

func TestSeedIsIdempotent(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	snapshot := loadSeed(t)

	version, changed, err := store.SaveCharacter(ctx, snapshot)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if !changed || version != 1 {
		t.Fatalf("first seed: version %d, changed %t", version, changed)
	}
	again, changed, err := store.SaveCharacter(ctx, snapshot)
	if err != nil {
		t.Fatalf("seed again: %v", err)
	}
	if changed || again != version {
		t.Fatalf("second seed: version %d, changed %t", again, changed)
	}
	friends, err := store.Friends(ctx, snapshot.Profile.ID)
	if err != nil {
		t.Fatalf("friends: %v", err)
	}
	if len(friends) != len(snapshot.Friends) {
		t.Fatalf("friends = %d, want %d", len(friends), len(snapshot.Friends))
	}
}

func TestProfileChangeCreatesVersion(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	snapshot := loadSeed(t)
	first, _, err := store.SaveCharacter(ctx, snapshot)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	snapshot.Profile.Job = "старший киномеханик"
	second, changed, err := store.SaveCharacter(ctx, snapshot)
	if err != nil {
		t.Fatalf("seed after edit: %v", err)
	}
	if !changed || second != first+1 {
		t.Fatalf("edit: version %d, changed %t, want %d and true", second, changed, first+1)
	}
	stored, err := store.LoadSnapshot(ctx, snapshot.Profile.ID, first)
	if err != nil {
		t.Fatalf("load old version: %v", err)
	}
	if stored.Profile.Job == snapshot.Profile.Job {
		t.Fatal("old version was rewritten by the new one")
	}
}

// профиль меняет только сид: состояние сессии и архивирование друга его не трогают.
func TestStateDoesNotTouchProfile(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	snapshot := loadSeed(t)
	if _, _, err := store.SaveCharacter(ctx, snapshot); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before, err := store.Character(ctx, snapshot.Profile.ID)
	if err != nil {
		t.Fatalf("character: %v", err)
	}
	if err := store.SaveSessionProfile(ctx, "s-1", snapshot.Profile.ID, 1); err != nil {
		t.Fatalf("save session profile: %v", err)
	}
	if err := store.ArchiveFriend(ctx, snapshot.Profile.ID, snapshot.Friends[0].Slug); err != nil {
		t.Fatalf("archive friend: %v", err)
	}
	after, err := store.Character(ctx, snapshot.Profile.ID)
	if err != nil {
		t.Fatalf("character after: %v", err)
	}
	if before.Name != after.Name || before.Job != after.Job || len(before.Habits) != len(after.Habits) {
		t.Fatal("profile changed by state that does not belong to it")
	}
}

func TestFriendIsArchivedNotDeleted(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	snapshot := loadSeed(t)
	if _, _, err := store.SaveCharacter(ctx, snapshot); err != nil {
		t.Fatalf("seed: %v", err)
	}
	slug := snapshot.Friends[0].Slug
	if err := store.ArchiveFriend(ctx, snapshot.Profile.ID, slug); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if err := store.ArchiveFriend(ctx, snapshot.Profile.ID, slug); !errors.Is(err, character.ErrNotFound) {
		t.Fatalf("second archive = %v, want ErrNotFound", err)
	}
	friends, err := store.Friends(ctx, snapshot.Profile.ID)
	if err != nil {
		t.Fatalf("friends: %v", err)
	}
	archived := false
	for _, friend := range friends {
		if friend.Slug == slug {
			archived = friend.Archived
		}
	}
	if !archived {
		t.Fatal("friend is not marked archived")
	}
	// физическое удаление запрещено схемой: прошлые упоминания должны остаться объяснимыми
	_, err = store.pool.Exec(ctx, "delete from character_friends where character_id = $1 and slug = $2", snapshot.Profile.ID, slug)
	if err == nil || !strings.Contains(err.Error(), "archived, not deleted") {
		t.Fatalf("delete friend = %v, want the archive error", err)
	}
}

func TestSessionKeepsProfileVersion(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	snapshot := loadSeed(t)
	version, _, err := store.SaveCharacter(ctx, snapshot)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := store.SaveSessionProfile(ctx, "s-1", snapshot.Profile.ID, version); err != nil {
		t.Fatalf("save session profile: %v", err)
	}
	stored, err := store.SessionProfileVersion(ctx, "s-1")
	if err != nil {
		t.Fatalf("read session profile: %v", err)
	}
	if stored != version {
		t.Fatalf("session version = %d, want %d", stored, version)
	}
}

func TestOpeningIsWrittenOnce(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	if err := store.CreateConversation(ctx, core.Conversation{ID: "c-open", UserID: "u1"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	first, err := store.EnsureOpening(ctx, "c-open", "слушай, ты вовремя")
	if err != nil {
		t.Fatalf("opening: %v", err)
	}
	if first.Seq != 1 {
		t.Fatalf("opening seq = %d, want 1", first.Seq)
	}
	again, err := store.EnsureOpening(ctx, "c-open", "слушай, ты вовремя")
	if err != nil {
		t.Fatalf("opening again: %v", err)
	}
	if again.Seq != first.Seq {
		t.Fatalf("second opening seq = %d, want %d", again.Seq, first.Seq)
	}
	history, err := store.LoadHistory(ctx, "c-open")
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("history has %d messages, want 1", len(history))
	}
}

func TestResetRemovesConversationAndSessions(t *testing.T) {
	storage := newStore(t)
	ctx := context.Background()
	snapshot := loadSeed(t)
	version, _, err := storage.SaveCharacter(ctx, snapshot)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	seedConversation(t, storage, "c-reset", 1)
	if err := storage.SaveSessionProfile(ctx, "s-c-reset", snapshot.Profile.ID, version); err != nil {
		t.Fatalf("session profile: %v", err)
	}
	if err := storage.ResetConversation(ctx, "u2", "c-reset"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("foreign reset = %v, want ErrNotFound", err)
	}
	if err := storage.ResetConversation(ctx, "u1", "c-reset"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if history, err := storage.LoadHistory(ctx, "c-reset"); err == nil && len(history) > 0 {
		t.Fatalf("history survived the reset: %d messages", len(history))
	}
	if _, err := storage.LoadConversation(ctx, "c-reset"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("conversation = %v, want ErrNotFound", err)
	}
	if _, err := storage.SessionProfileVersion(ctx, "s-c-reset"); err == nil {
		t.Fatal("session profile survived the reset")
	}
}

// правила поведения: чтение для промпта, чтение для приёмки и замена списка
func TestRulesFollowTheCanon(t *testing.T) {
	store := newStore(t)
	ctx := context.Background()
	snapshot := loadSeed(t)
	snapshot.Rules = []character.Rule{
		{Slug: "first", Text: "не признавайся, что ты программа", Enabled: true, Position: 1},
		{Slug: "second", Text: "пиши коротко", Enabled: false, Position: 2},
	}
	if _, _, err := store.SaveCharacter(ctx, snapshot); err != nil {
		t.Fatalf("save character: %v", err)
	}

	promptRules, err := store.Rules(ctx, snapshot.Profile.ID)
	if err != nil {
		t.Fatalf("rules: %v", err)
	}
	if len(promptRules) != 1 || promptRules[0].Slug != "first" {
		t.Fatalf("prompt rules = %+v, want only the enabled one", promptRules)
	}

	all, err := store.AllRules(ctx, snapshot.Profile.ID)
	if err != nil {
		t.Fatalf("all rules: %v", err)
	}
	if len(all) != 2 || all[1].Enabled {
		t.Fatalf("all rules = %+v, want both with the second disabled", all)
	}

	snapshot.Rules = []character.Rule{{Slug: "third", Text: "не выдумывай фактов", Enabled: true, Position: 1}}
	version, changed, err := store.SaveCharacter(ctx, snapshot)
	if err != nil {
		t.Fatalf("save character again: %v", err)
	}
	if !changed {
		t.Fatal("rules change did not create a new canon version")
	}
	all, err = store.AllRules(ctx, snapshot.Profile.ID)
	if err != nil {
		t.Fatalf("all rules after replace: %v", err)
	}
	if len(all) != 1 || all[0].Slug != "third" {
		t.Fatalf("stale rules survived: %+v", all)
	}
	stored, err := store.LoadSnapshot(ctx, snapshot.Profile.ID, version)
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	if len(stored.Rules) != 1 || stored.Rules[0].Text != "не выдумывай фактов" {
		t.Fatalf("snapshot has no rules: %+v", stored.Rules)
	}
}
