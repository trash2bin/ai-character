// Тесты сборки промпта: скрытые заметки попадают в блок notes и усекаются по лимиту.
package character

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/trash2bin/ai-character/internal/city"
	"github.com/trash2bin/ai-character/internal/reaction"
)

type fakeCanon struct{}

func (fakeCanon) Character(context.Context, string) (Profile, error) { return sampleProfile(), nil }
func (fakeCanon) Friends(context.Context, string) ([]Friend, error)  { return nil, nil }
func (fakeCanon) Topics(context.Context, string) ([]Topic, error)    { return nil, nil }
func (fakeCanon) Rules(context.Context, string) ([]Rule, error)      { return nil, nil }
func (fakeCanon) AllRules(context.Context, string) ([]Rule, error)   { return nil, nil }
func (fakeCanon) CurrentVersion(context.Context, string) (int, error) {
	return 1, nil
}

type fakeNotes struct {
	lines []string
	limit int
	err   error
}

func (f *fakeNotes) NoteLines(_ context.Context, _ string, limit int) ([]string, error) {
	f.limit = limit
	if f.err != nil {
		return nil, f.err
	}
	if limit > 0 && len(f.lines) > limit {
		return f.lines[len(f.lines)-limit:], nil
	}
	return f.lines, nil
}

type fakeFacts struct {
	facts PromptFacts
	err   error
}

func (f fakeFacts) FactsForPrompt(context.Context, string, int) (PromptFacts, error) {
	return f.facts, f.err
}

type fakeReactions struct {
	lines []reaction.OnReply
	err   error
}

func (f fakeReactions) ReactionsForPrompt(context.Context, string, int) ([]reaction.OnReply, error) {
	return f.lines, f.err
}

func composerWithNotes(notes *fakeNotes, limit int) *Composer {
	return &Composer{Reader: fakeCanon{}, Notes: notes, NotesLimit: limit, ID: "nina", Limit: -1}
}

func TestPromptCarriesTheHiddenNotes(t *testing.T) {
	notes := &fakeNotes{lines: []string{"ездила к родителям", "в четверг обещала позвонить маме"}}
	text, version, err := composerWithNotes(notes, 0).Prompt(context.Background(), "c1")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if version != 1 {
		t.Fatalf("version = %d, want the canon version", version)
	}
	for _, line := range notes.lines {
		if !strings.Contains(text, line) {
			t.Fatalf("prompt has no note %q: %s", line, text)
		}
	}
	// без лимита берётся умолчание, а не «все заметки»
	if notes.limit != 20 {
		t.Fatalf("notes limit = %d, want the default", notes.limit)
	}
}

// блок заметок необязателен: без него разговор продолжается
func TestPromptSurvivesWithoutNotes(t *testing.T) {
	broken := composerWithNotes(&fakeNotes{err: errors.New("notes are down")}, 0)
	text, _, err := broken.Prompt(context.Background(), "c1")
	if err != nil {
		t.Fatalf("prompt without notes: %v", err)
	}
	if strings.Contains(text, "Заметки к разговору") {
		t.Fatalf("prompt has a notes block although the reader failed: %s", text)
	}
	if !strings.Contains(text, "Тебя зовут") {
		t.Fatalf("prompt lost the profile block: %s", text)
	}
	// пустой диалог не читает заметки вовсе
	silent := &fakeNotes{lines: []string{"заметка"}}
	if _, _, err := composerWithNotes(silent, 0).Prompt(context.Background(), ""); err != nil {
		t.Fatalf("prompt without a dialog: %v", err)
	}
	if silent.limit != 0 {
		t.Fatal("notes are read for an empty conversation")
	}
}

// автогенерация имён не создаёт дублей с уже занятыми слагами
func TestNormalizeRulesAvoidsSlugCollisions(t *testing.T) {
	rules := normalizeRules([]Rule{
		{Slug: "rule-1", Text: "первое", Enabled: true},
		{Text: "второе", Enabled: true},
		{Text: "третье", Enabled: false},
	})
	seen := map[string]bool{}
	for _, rule := range rules {
		if seen[rule.Slug] {
			t.Fatalf("slug %q is declared twice", rule.Slug)
		}
		seen[rule.Slug] = true
	}
	if len(rules) != 3 || rules[0].Position != 1 || rules[2].Position != 3 {
		t.Fatalf("rules = %+v, want three rules with positions in order", rules)
	}
	if rules[2].Enabled {
		t.Fatal("the disabled flag was lost")
	}
}

// предпочтение приходит из памяти и попадает в свой блок
func TestPromptCarriesPreferencesFromMemory(t *testing.T) {
	composer := &Composer{
		Reader: fakeCanon{}, ID: "nina", Limit: -1,
		Facts: fakeFacts{facts: PromptFacts{About: []string{"работа: киномеханик"}, Manner: []string{"просил говорить короче"}, Total: 1, Limit: 50}},
	}
	text, _, err := composer.Prompt(context.Background(), "c1")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if !strings.Contains(text, "Как с тобой говорить:") || !strings.Contains(text, "- просил говорить короче") {
		t.Fatalf("preferences are not in the prompt: %s", text)
	}
}

// реакция приходит в контекст событием: значок и текст реплики
func TestPromptCarriesReactionsAsEvents(t *testing.T) {
	composer := &Composer{
		Reader: fakeCanon{}, ID: "nina", Limit: -1,
		Reactions: fakeReactions{lines: []reaction.OnReply{{Seq: 4, Reaction: reaction.Confused, Reply: "Нина, ты как?"}}},
	}
	text, _, err := composer.Prompt(context.Background(), "c1")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if !strings.Contains(text, "на реплику «Нина, ты как?» он отреагировал 😕") {
		t.Fatalf("reaction is not in the prompt: %s", text)
	}
	// без реакций блок не появляется и ответ не ломается
	silent := &Composer{Reader: fakeCanon{}, ID: "nina", Limit: -1, Reactions: fakeReactions{err: errors.New("down")}}
	plain, _, err := silent.Prompt(context.Background(), "c1")
	if err != nil {
		t.Fatalf("prompt without reactions: %v", err)
	}
	if strings.Contains(plain, "Реакции человека") {
		t.Fatalf("reactions block is in the prompt although the reader failed: %s", plain)
	}
}

type fakeCity struct {
	profile city.Profile
	places  []city.Place
}

func (f *fakeCity) CityProfile(context.Context) (city.Profile, error) { return f.profile, nil }

func (f *fakeCity) CityPlaces(_ context.Context, _ city.PlaceFilter) ([]city.Place, error) {
	return f.places, nil
}

// город приходит из справочника: смена названия в профиле меняет собранный промпт
func TestPromptTakesTheCityFromTheProfile(t *testing.T) {
	composer := &Composer{Reader: fakeCanon{}, ID: "nina", Limit: -1, City: &fakeCity{
		profile: city.Profile{Slug: "spb", Name: "Санкт-Петербург", Country: "Россия", Timezone: "Europe/Moscow"},
		places:  []city.Place{{ID: "pyshechnaya", Name: "Пышечная", Kind: "cafe", District: "Центральный"}},
	}}
	text, _, err := composer.Prompt(context.Background(), "c1")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if !strings.Contains(text, "Санкт-Петербург, Россия") {
		t.Fatalf("city is not in the prompt: %s", text)
	}
	if !strings.Contains(text, "- Пышечная (Центральный)") {
		t.Fatalf("places are not in the prompt: %s", text)
	}
	composer.City = &fakeCity{profile: city.Profile{Slug: "msk", Name: "Москва", Country: "Россия", Timezone: "Europe/Moscow"}}
	renamed, _, err := composer.Prompt(context.Background(), "c1")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if strings.Contains(renamed, "Санкт-Петербург") || !strings.Contains(renamed, "Москва, Россия") {
		t.Fatalf("prompt kept the old city: %s", renamed)
	}
}

// без города в справочнике блок не собирается, а ответ не ломается
func TestPromptWithoutCityHasNoBlock(t *testing.T) {
	composer := &Composer{Reader: fakeCanon{}, ID: "nina", Limit: -1, City: &fakeCity{}}
	text, _, err := composer.Prompt(context.Background(), "c1")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if strings.Contains(text, "Где ты живёшь") {
		t.Fatalf("city block is in the prompt although the city is not seeded: %s", text)
	}
}

// мест в блоке города не больше восьми: справочник не вытесняет разговор
func TestPromptCapsTheCityPlaces(t *testing.T) {
	places := make([]city.Place, 0, 12)
	for index := 0; index < 12; index++ {
		places = append(places, city.Place{ID: "place", Name: "Место " + string(rune('а'+index))})
	}
	composer := &Composer{Reader: fakeCanon{}, ID: "nina", Limit: -1, City: &fakeCity{
		profile: city.Profile{Slug: "spb", Name: "Санкт-Петербург", Timezone: "Europe/Moscow"},
		places:  places,
	}}
	text, _, err := composer.Prompt(context.Background(), "c1")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if got := strings.Count(text, "- Место "); got != cityPlacesLimit {
		t.Fatalf("places in the prompt = %d, want %d", got, cityPlacesLimit)
	}
}
