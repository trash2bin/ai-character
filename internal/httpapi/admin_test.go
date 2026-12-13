// Тесты группы приёмки: без флага маршрутов нет, с флагом они отвечают.
package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminRoutesAreAbsentWithoutFlag(t *testing.T) {
	handler := Routes(testDeps(nil))

	res := do(t, handler, http.MethodGet, "/api/admin/actions", "")
	if res.Code != http.StatusNotFound {
		t.Fatalf("status: %d", res.Code)
	}
}

func TestAdminRoutesAnswerWithFlag(t *testing.T) {
	deps := testDeps(nil)
	deps.Admin = true
	handler := Routes(deps)

	res := do(t, handler, http.MethodGet, "/api/admin/actions", "")
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "greeting") {
		t.Fatalf("status: %d %q", res.Code, res.Body.String())
	}
}

func TestGreetingIsEditedThroughAdminPanel(t *testing.T) {
	deps := testDeps(nil)
	deps.Admin = true
	deps.Identity = identityFor(t, &fakeUsers{})
	deps.Character = &fakeCharacter{}
	handler := Routes(deps)

	request := httptest.NewRequest(http.MethodPut, "/api/admin/character/greeting", strings.NewReader(`{"greeting":"слушай"}`))
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body)
	}
	if deps.Character.(*fakeCharacter).greeting != "слушай" {
		t.Fatalf("greeting = %q", deps.Character.(*fakeCharacter).greeting)
	}
}

type fakeConversations struct {
	reset []string
	err   error
}

func (f *fakeConversations) ConversationOwner(context.Context, string) (string, error) {
	return "", nil
}

func (f *fakeConversations) ResetConversation(_ context.Context, userID, conversationID string) error {
	if f.err != nil {
		return f.err
	}
	f.reset = append(f.reset, userID+"|"+conversationID)
	return nil
}

func TestConversationResetThroughAdminPanel(t *testing.T) {
	deps := testDeps(nil)
	deps.Admin = true
	deps.Identity = identityFor(t, &fakeUsers{})
	deps.Chat = &fakeChat{}
	deps.Conversations = &fakeConversations{}
	request := httptest.NewRequest(http.MethodDelete, "/api/admin/conversations/c1", nil)
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	Routes(deps).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body)
	}
	reset := deps.Conversations.(*fakeConversations).reset
	if len(reset) != 1 || reset[0] != "u-1|c1" {
		t.Fatalf("reset = %v", reset)
	}
}

func TestConversationResetIsAbsentWithoutFlag(t *testing.T) {
	deps := testDeps(nil)
	deps.Identity = identityFor(t, &fakeUsers{})
	deps.Chat = &fakeChat{}
	deps.Conversations = &fakeConversations{}
	request := httptest.NewRequest(http.MethodDelete, "/api/admin/conversations/c1", nil)
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	Routes(deps).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
}

func TestGreetingEditIsAbsentWithoutFlag(t *testing.T) {
	deps := testDeps(nil)
	deps.Identity = identityFor(t, &fakeUsers{})
	deps.Character = &fakeCharacter{}
	request := httptest.NewRequest(http.MethodPut, "/api/admin/character/greeting", strings.NewReader(`{"greeting":"слушай"}`))
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	Routes(deps).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
}
