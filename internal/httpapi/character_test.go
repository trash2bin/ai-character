// Маршруты канона: карточка персонажа и первая реплика диалога.
package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/trash2bin/ai-character/internal/character"
)

type fakeCharacter struct {
	card     character.Card
	err      error
	greeting string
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
