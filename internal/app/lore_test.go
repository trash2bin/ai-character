// Свежесть лора на живой базе: публикация события и правка профиля видны поиску без ручной команды.
package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"

	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/life"
	"github.com/trash2bin/ai-character/internal/memory"
)

// дожидается переиндексации, которую запустил предыдущий сигнал
func waitLore(t *testing.T, built *App) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := built.Lore.Wait(ctx); err != nil {
		t.Fatalf("wait for the lore refresh: %v", err)
	}
}

// тексты записей лора, в которых встречается строка
func loreTexts(t *testing.T, built *App, query string) []string {
	t.Helper()
	hits, err := built.Memory.Search(context.Background(), "", []memory.Kind{memory.KindLore}, query, 20)
	if err != nil {
		t.Fatalf("search the lore: %v", err)
	}
	texts := make([]string, 0, len(hits))
	for _, hit := range hits {
		texts = append(texts, hit.Text)
	}
	return texts
}

func loreContains(texts []string, want string) bool {
	for _, text := range texts {
		if strings.Contains(text, want) {
			return true
		}
	}
	return false
}

// наступившее событие попадает в поиск само: команду переиндексации никто не звал
func TestPublishedLifeEventBecomesSearchable(t *testing.T) {
	built := newTestAppWith(t, memoryConfig(t), &llm.ScriptedClient{})
	ctx := context.Background()
	waitLore(t, built)

	// событие лежит в каноне без сигнала: индекс обязан обновиться публикацией, а не записью
	built.Store.SetLoreHook(nil)
	event := life.Event{ID: "remont", Kind: life.KindHome, Text: "Вывезли кресла из квартиры", Active: true, TellUser: true}
	if err := built.Store.SaveLifeEvent(ctx, event); err != nil {
		t.Fatalf("save the event: %v", err)
	}
	built.Store.SetLoreHook(built.Lore.Notify)
	if loreContains(loreTexts(t, built, "кресла"), "Вывезли кресла") {
		t.Fatal("the event reached the index before it was published")
	}

	if err := built.Store.CreateConversation(ctx, core.Conversation{ID: "c-lore", UserID: "u-lore"}); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	slot := time.Date(2024, time.May, 1, 9, 0, 0, 0, time.UTC)
	if _, _, err := built.Store.AppendMachineMessage(ctx, "c-lore", life.Publication{
		Text:      event.Text,
		SourceRef: "life:" + event.ID + "@" + slot.Format(time.RFC3339),
		EventID:   event.ID,
		SlotAt:    slot,
	}); err != nil {
		t.Fatalf("publish the event: %v", err)
	}
	waitLore(t, built)

	if !loreContains(loreTexts(t, built, "кресла"), "Вывезли кресла") {
		t.Fatalf("the published event is not in the index")
	}
}

// правка профиля гасит старый текст: поиск отдаёт только действующую версию
func TestEditedProfileDropsTheOldLoreText(t *testing.T) {
	built := newTestAppWith(t, memoryConfig(t), &llm.ScriptedClient{})
	ctx := context.Background()
	waitLore(t, built)
	if !loreContains(loreTexts(t, built, "кем работает Нина"), "помощник киномеханика") {
		t.Fatal("the seeded job is not in the index")
	}

	snapshot := seedCanon(t, built)
	snapshot.Profile.Job = "киномеханик в «Авроре»"
	snapshot.Profile.Biography = "Перешла в аппаратную и держит смену одна."
	if _, _, err := built.Store.SaveCharacter(ctx, snapshot); err != nil {
		t.Fatalf("save the profile: %v", err)
	}
	waitLore(t, built)

	texts := loreTexts(t, built, "кем работает Нина")
	if !loreContains(texts, "киномеханик в «Авроре»") {
		t.Fatalf("the new job is not in the index: %v", texts)
	}
	if loreContains(texts, "помощник киномеханика") {
		t.Fatalf("the replaced job is still searchable: %v", texts)
	}
	if loreContains(texts, "Родилась в Выборге") {
		t.Fatalf("the replaced biography is still searchable: %v", texts)
	}
}

// правка события жизни гасит прежний текст того же события
func TestEditedLifeEventReplacesItsLoreText(t *testing.T) {
	built := newTestAppWith(t, memoryConfig(t), &llm.ScriptedClient{})
	ctx := context.Background()
	event := life.Event{
		ID: "remont", Kind: life.KindHome, Text: "Вывезли кресла из квартиры", Active: true, TellUser: true,
	}
	if err := built.Store.SaveLifeEvent(ctx, event); err != nil {
		t.Fatalf("save the event: %v", err)
	}
	waitLore(t, built)
	if !loreContains(loreTexts(t, built, "что с креслами"), "Вывезли кресла") {
		t.Fatal("the new event is not in the index")
	}

	event.Text = "Кресла вернули в квартиру после ремонта"
	if err := built.Store.SaveLifeEvent(ctx, event); err != nil {
		t.Fatalf("edit the event: %v", err)
	}
	waitLore(t, built)
	texts := loreTexts(t, built, "что с креслами")
	if !loreContains(texts, "Кресла вернули") {
		t.Fatalf("the edited event is not in the index: %v", texts)
	}
	if loreContains(texts, "Вывезли кресла") {
		t.Fatalf("the previous event text is still searchable: %v", texts)
	}
}

// архивный друг уходит из поиска: его текст больше не действует
func TestArchivedFriendLeavesTheLoreIndex(t *testing.T) {
	built := newTestAppWith(t, memoryConfig(t), &llm.ScriptedClient{})
	ctx := context.Background()
	waitLore(t, built)
	if !loreContains(loreTexts(t, built, "кто такая Марина"), "Марина Гусева") {
		t.Fatal("the seeded friend is not in the index")
	}

	if err := built.Store.ArchiveFriend(ctx, "nina", "marina"); err != nil {
		t.Fatalf("archive the friend: %v", err)
	}
	waitLore(t, built)
	if loreContains(loreTexts(t, built, "кто такая Марина"), "Марина Гусева") {
		t.Fatal("the archived friend is still searchable")
	}
}

// провайдер эмбеддингов сломан: правка канона проходит, индекс остаётся пустым
func TestBrokenEmbeddingsDoNotStopTheProfileSave(t *testing.T) {
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(broken.Close)
	cfg := testConfig()
	cfg.Embedding = config.Embedding{BaseURL: broken.URL, Model: "test-embed", Dims: 1536, Timeout: 5 * time.Second}
	cfg.Memory = config.Memory{
		MaxCallsPerSession: 5, MaxFacts: 50, SearchLimit: 5, MinSimilarity: 0.25, EpisodeMessages: 6,
	}
	built := newTestAppWith(t, cfg, &llm.ScriptedClient{})
	ctx := context.Background()
	waitLore(t, built)

	snapshot := seedCanon(t, built)
	snapshot.Profile.Job = "кассир"
	if _, changed, err := built.Store.SaveCharacter(ctx, snapshot); err != nil || !changed {
		t.Fatalf("save the profile: %v, changed = %v", err, changed)
	}
	waitLore(t, built)

	count, err := built.Store.CountIndexRecords(ctx, "test-embed")
	if err != nil {
		t.Fatalf("count the index: %v", err)
	}
	if count != 0 {
		t.Fatalf("index records = %d, want none while the provider is down", count)
	}
	profile, err := built.Store.Character(ctx, "nina")
	if err != nil {
		t.Fatalf("read the profile: %v", err)
	}
	if profile.Job != "кассир" {
		t.Fatalf("job = %q, want the saved one", profile.Job)
	}
}
