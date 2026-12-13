package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/auth"
	"github.com/trash2bin/ai-character/internal/chat"
)

type fakeChat struct {
	mu        sync.Mutex
	sent      []string
	cancelled []string
	sendErr   error
	cancelErr error
	events    []chat.Event
	reset     bool
	final     string
	history   []chat.Message
	readErr   error
	queued    bool
	owner     string
}

func (f *fakeChat) Forget(string) {}

func (f *fakeChat) OwnsSession(_ context.Context, userID, sessionID string) error {
	if f.owner != "" && f.owner != userID {
		return chat.ErrNotFound
	}
	return nil
}

func (f *fakeChat) Opening(_ context.Context, _ string, conversationID string) (chat.Message, error) {
	if f.readErr != nil {
		return chat.Message{}, f.readErr
	}
	return chat.Message{Seq: 1, Role: "assistant", Text: "привет"}, nil
}

func (f *fakeChat) Send(_ context.Context, userID, conversationID, text string) (chat.Turn, error) {
	if f.sendErr != nil {
		return chat.Turn{}, f.sendErr
	}
	f.mu.Lock()
	f.sent = append(f.sent, userID+"|"+conversationID+"|"+text)
	f.mu.Unlock()
	if f.queued {
		return chat.Turn{ConversationID: conversationID, Queued: true}, nil
	}
	return chat.Turn{ConversationID: conversationID, SessionID: "s-" + conversationID}, nil
}

func (f *fakeChat) Subscribe(_ string, after uint64) ([]chat.Event, *chat.Subscriber, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	replay := f.events
	if after > 0 {
		replay = nil
		for _, event := range f.events {
			if event.ID > after {
				replay = append(replay, event)
			}
		}
	}
	return replay, nil, f.reset, nil
}

func (f *fakeChat) Cancel(_ context.Context, userID, sessionID string) error {
	if f.cancelErr != nil {
		return f.cancelErr
	}
	f.mu.Lock()
	f.cancelled = append(f.cancelled, userID+"|"+sessionID)
	f.mu.Unlock()
	return nil
}

func (f *fakeChat) FinalText(context.Context, string) (string, error) { return f.final, nil }

func (f *fakeChat) History(_ context.Context, _, conversationID, cursor string, limit int) (chat.Page, error) {
	if f.readErr != nil {
		return chat.Page{}, f.readErr
	}
	return chat.Page{ConversationID: conversationID, Messages: f.history, NextCursor: cursor}, nil
}

func (f *fakeChat) State(_ context.Context, _, conversationID string) (chat.State, error) {
	if f.readErr != nil {
		return chat.State{}, f.readErr
	}
	return chat.State{ConversationID: conversationID, SessionID: "s-1", Status: "running", Busy: true}, nil
}

func chatRoutes(t *testing.T, chatService Chat) http.Handler {
	t.Helper()
	deps := testDeps(nil)
	deps.Chat = chatService
	deps.Identity = identityFor(t, &fakeUsers{})
	return Routes(deps)
}

func signedCookie(t *testing.T) *http.Cookie {
	t.Helper()
	signer, err := auth.NewSigner("ch_uid", []byte("0123456789abcdef0123456789abcdef"), time.Hour)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	return &http.Cookie{Name: "ch_uid", Value: signer.Sign("u-1")}
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, dst any) error {
	t.Helper()
	return json.Unmarshal(rec.Body.Bytes(), dst)
}

// реплика во время хода принимается очередью: сессии ещё нет, ответ ждёт
func TestQueuedMessageIsAcceptedWithoutSession(t *testing.T) {
	fake := &fakeChat{queued: true}
	handler := chatRoutes(t, fake)
	request := httptest.NewRequest(http.MethodPost, "/api/conversations/c1/messages", strings.NewReader(`{"text":"подожди"}`))
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body)
	}
	var turn chat.Turn
	if err := decodeBody(t, recorder, &turn); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !turn.Queued || turn.SessionID != "" || turn.ConversationID != "c1" {
		t.Fatalf("turn = %+v, want a queued reply without a session", turn)
	}
	if len(fake.sent) != 1 {
		t.Fatalf("sent = %v, want the reply accepted", fake.sent)
	}
}

func TestSendMessageConfirmsTurn(t *testing.T) {
	fake := &fakeChat{}
	handler := chatRoutes(t, fake)
	request := httptest.NewRequest(http.MethodPost, "/api/conversations/c1/messages", strings.NewReader(`{"text":"привет"}`))
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", recorder.Code, recorder.Body)
	}
	var turn chat.Turn
	if err := decodeBody(t, recorder, &turn); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if turn.SessionID != "s-c1" || turn.ConversationID != "c1" {
		t.Fatalf("turn = %+v", turn)
	}
	if len(fake.sent) != 1 || fake.sent[0] != "u-1|c1|привет" {
		t.Fatalf("sent = %v", fake.sent)
	}
}

func TestSendMessageRejectsEmptyText(t *testing.T) {
	handler := chatRoutes(t, &fakeChat{sendErr: chat.ErrValidation})
	request := httptest.NewRequest(http.MethodPost, "/api/conversations/c1/messages", strings.NewReader(`{"text":""}`))
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestSendMessageNeedsIdentity(t *testing.T) {
	handler := chatRoutes(t, &fakeChat{})
	request := httptest.NewRequest(http.MethodPost, "/api/conversations/c1/messages", strings.NewReader(`{"text":"привет"}`))
	request.AddCookie(&http.Cookie{Name: "ch_uid", Value: "u-1.forged"})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestEventsStreamReplaysAndFormats(t *testing.T) {
	fake := &fakeChat{events: []chat.Event{
		{ID: 1, Data: core.Event{Kind: core.EventText, Text: "а"}},
		{ID: 2, Data: core.Event{Kind: core.EventCompleted}},
	}}
	handler := chatRoutes(t, fake)
	request := httptest.NewRequest(http.MethodGet, "/api/sessions/s-c1/events", nil)
	request.AddCookie(signedCookie(t))
	request.Header.Set("Last-Event-ID", "1")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	body := recorder.Body.String()
	if strings.Count(body, "id: ") != 1 || !strings.Contains(body, "id: 2\nevent: completed\n") {
		t.Fatalf("body = %q", body)
	}
	if strings.Contains(body, "id: 1\n") {
		t.Fatalf("replayed a known event: %q", body)
	}
	if got := recorder.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("content type = %q", got)
	}
}

func TestEventsStreamSendsResetWithFinalText(t *testing.T) {
	fake := &fakeChat{reset: true, final: "итог"}
	handler := chatRoutes(t, fake)
	request := httptest.NewRequest(http.MethodGet, "/api/sessions/s-c1/events", nil)
	request.AddCookie(signedCookie(t))
	request.Header.Set("Last-Event-ID", "7")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	body := recorder.Body.String()
	if strings.Contains(body, "id: ") {
		t.Fatalf("reset carries an id: %q", body)
	}
	if !strings.Contains(body, "event: reset\n") || !strings.Contains(body, `"text":"итог"`) {
		t.Fatalf("body = %q", body)
	}
}

func TestEventsStreamRejectsBadLastEventID(t *testing.T) {
	handler := chatRoutes(t, &fakeChat{})
	request := httptest.NewRequest(http.MethodGet, "/api/sessions/s-c1/events", nil)
	request.AddCookie(signedCookie(t))
	request.Header.Set("Last-Event-ID", "abc")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestCancelSession(t *testing.T) {
	fake := &fakeChat{}
	handler := chatRoutes(t, fake)
	request := httptest.NewRequest(http.MethodPost, "/api/sessions/s-c1/cancel", nil)
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d", recorder.Code)
	}
	if len(fake.cancelled) != 1 || fake.cancelled[0] != "u-1|s-c1" {
		t.Fatalf("cancelled = %v", fake.cancelled)
	}
}

func TestCancelUnknownSessionIsNotFound(t *testing.T) {
	handler := chatRoutes(t, &fakeChat{cancelErr: chat.ErrNotFound})
	request := httptest.NewRequest(http.MethodPost, "/api/sessions/s-c1/cancel", nil)
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestChatErrorsStayOpaque(t *testing.T) {
	handler := chatRoutes(t, &fakeChat{sendErr: errors.New("pq: password for app failed")})
	request := httptest.NewRequest(http.MethodPost, "/api/conversations/c1/messages", strings.NewReader(`{"text":"x"}`))
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", recorder.Code)
	}
	if strings.Contains(recorder.Body.String(), "password") {
		t.Fatalf("body leaks internals: %q", recorder.Body.String())
	}
}

func TestHeartbeatKeepsStreamOpen(t *testing.T) {
	fake := &fakeChat{}
	handler := chatRoutes(t, fake)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	request := httptest.NewRequest(http.MethodGet, "/api/sessions/s-c1/events", nil).WithContext(ctx)
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestConversationMessagesReturnsHistory(t *testing.T) {
	fake := &fakeChat{history: []chat.Message{
		{Role: "user", Text: "вопрос"},
		{Role: "assistant", Text: "ответ"},
	}}
	handler := chatRoutes(t, fake)
	request := httptest.NewRequest(http.MethodGet, "/api/conversations/c1/messages", nil)
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	var body chat.Page
	if err := decodeBody(t, recorder, &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.ConversationID != "c1" || len(body.Messages) != 2 || body.Messages[1].Text != "ответ" {
		t.Fatalf("body = %+v", body)
	}
}

func TestConversationStateTellsRunningTurn(t *testing.T) {
	handler := chatRoutes(t, &fakeChat{})
	request := httptest.NewRequest(http.MethodGet, "/api/conversations/c1", nil)
	request.AddCookie(signedCookie(t))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	var state chat.State
	if err := decodeBody(t, recorder, &state); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if state.SessionID != "s-1" || state.Status != "running" || !state.Busy {
		t.Fatalf("state = %+v", state)
	}
}

func TestHistoryRejectsBadLimit(t *testing.T) {
	handler := chatRoutes(t, &fakeChat{})
	for _, limit := range []string{"0", "-1", "1000", "abc"} {
		request := httptest.NewRequest(http.MethodGet, "/api/conversations/c1/messages?limit="+limit, nil)
		request.AddCookie(signedCookie(t))
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("limit %s: status = %d", limit, recorder.Code)
		}
	}
}

func TestConversationReadsHideForeignConversation(t *testing.T) {
	handler := chatRoutes(t, &fakeChat{readErr: chat.ErrNotFound})
	for _, path := range []string{"/api/conversations/c1", "/api/conversations/c1/messages"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(signedCookie(t))
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d", path, recorder.Code)
		}
	}
}

// поток сессии не отдаётся чужому: чужой session_id неотличим от несуществующего
func TestSessionEventsRefuseAForeignSession(t *testing.T) {
	fake := &fakeChat{owner: "user-1"}
	handler := chatRoutes(t, fake)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/sessions/s1/events", nil)
	request = request.WithContext(auth.WithUser(request.Context(), "user-2"))
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
}
