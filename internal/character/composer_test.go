// Тесты сборки промпта: скрытые заметки попадают в блок notes и усекаются по лимиту.
package character

import (
	"context"
	"errors"
	"strings"
	"testing"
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
