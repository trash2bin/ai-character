// Маршруты канона: карточка персонажа и первая реплика диалога.
package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/trash2bin/ai-character/internal/character"
)

type fakeCharacter struct {
	card     character.Card
	err      error
	greeting string
	rules    []character.Rule
}

func (f *fakeCharacter) Card(context.Context) (character.Card, error) {
	return f.card, f.err
}

func (f *fakeCharacter) SetGreeting(_ context.Context, greeting string) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.greeting = greeting
	return f.card.Version + 1, nil
}

func (f *fakeCharacter) Rules(context.Context) ([]character.Rule, error) {
	return f.rules, f.err
}

func (f *fakeCharacter) SetRules(_ context.Context, rules []character.Rule) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.rules = rules
	return f.card.Version + 1, nil
}

func TestCharacterCardIsServed(t *testing.T) {
	deps := testDeps(nil)
	deps.Identity = identityFor(t, &fakeUsers{})
	deps.Character = &fakeCharacter{card: character.Card{
		Profile: character.Profile{ID: "nina", Name: "Нина Ковалёва", Age: 33},
		Friends: []character.Friend{{Slug: "marina", Name: "Марина Гусева", Warmth: 0.84}},
		Version: 2,
	}}
	request := httptest.NewRequest(http.MethodGet, "/api/character", nil)
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	Routes(deps).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body)
	}
	var card character.Card
	if err := decodeBody(t, recorder, &card); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if card.Profile.Name == "" || len(card.Friends) != 1 || card.Version != 2 {
		t.Fatalf("card = %+v", card)
	}
}

func TestMissingCanonIsInternalError(t *testing.T) {
	deps := testDeps(nil)
	deps.Identity = identityFor(t, &fakeUsers{})
	deps.Character = &fakeCharacter{err: character.ErrNotFound}
	request := httptest.NewRequest(http.MethodGet, "/api/character", nil)
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	Routes(deps).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", recorder.Code)
	}
}

func TestOpeningIsServed(t *testing.T) {
	deps := testDeps(nil)
	deps.Identity = identityFor(t, &fakeUsers{})
	deps.Chat = &fakeChat{}
	request := httptest.NewRequest(http.MethodPost, "/api/conversations/c1/opening", nil)
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	Routes(deps).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body)
	}
}

func TestRulesAreReadAndReplacedFromAdmin(t *testing.T) {
	fake := &fakeCharacter{card: character.Card{Version: 3}}
	deps := testDeps(nil)
	deps.Identity = identityFor(t, &fakeUsers{})
	deps.Admin = true
	deps.Character = fake
	router := Routes(deps)

	body := `{"rules":[{"slug":"no-program","text":"не признавайся, что ты программа","enabled":true},{"text":"пиши коротко","enabled":false}]}`
	request := httptest.NewRequest(http.MethodPut, "/api/admin/character/rules", strings.NewReader(body))
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("put rules status = %d, body %s", recorder.Code, recorder.Body)
	}
	if len(fake.rules) != 2 || fake.rules[1].Text != "пиши коротко" || fake.rules[1].Enabled {
		t.Fatalf("rules were not replaced: %+v", fake.rules)
	}

	request = httptest.NewRequest(http.MethodGet, "/api/admin/character/rules", nil)
	request.AddCookie(signedCookie(t))
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("get rules status = %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "не признавайся") {
		t.Fatalf("rules are not served: %s", recorder.Body)
	}
}

func TestRulesAreHiddenWithoutAdminMode(t *testing.T) {
	deps := testDeps(nil)
	deps.Identity = identityFor(t, &fakeUsers{})
	deps.Character = &fakeCharacter{}
	request := httptest.NewRequest(http.MethodGet, "/api/admin/character/rules", nil)
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	Routes(deps).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 without admin mode", recorder.Code)
	}
}
