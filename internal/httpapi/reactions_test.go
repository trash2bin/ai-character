// Тесты маршрутов реакций: только на реплику персонажа, идемпотентное снятие и скоуп владельца.
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/trash2bin/ai-character/internal/reaction"
)

type stubReactions struct {
	set     []int64
	deleted []int64
	setErr  error
}

func (s *stubReactions) SetReaction(_ context.Context, _ string, _ string, seq int64, _ reaction.Reaction) error {
	if s.setErr != nil {
		return s.setErr
	}
	s.set = append(s.set, seq)
	return nil
}

func (s *stubReactions) DeleteReaction(_ context.Context, _ string, _ string, seq int64) error {
	s.deleted = append(s.deleted, seq)
	return nil
}

type stubOwners struct {
	owner string
	err   error
}

func (s stubOwners) ConversationOwner(context.Context, string) (string, error) {
	return s.owner, s.err
}

func (s stubOwners) ResetConversation(context.Context, string, string) error { return nil }

func reactionDeps(stub *stubReactions, owners Conversations) Deps {
	deps := testDeps(nil)
	deps.Reactions = stub
	deps.Conversations = owners
	return deps
}

func TestReactionIsStoredOnTheCharacterReply(t *testing.T) {
	stub := &stubReactions{}
	handler := Routes(reactionDeps(stub, stubOwners{owner: "user-1"}))

	rec := doAsUserBody(t, handler, http.MethodPut, "/api/conversations/c1/messages/7/reaction", `{"reaction":"love"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if len(stub.set) != 1 || stub.set[0] != 7 {
		t.Fatalf("set = %v, want the seventh reply", stub.set)
	}
}

// отказ «реакция только на реплику персонажа» приходит своим кодом и статусом 400
func TestReactionOnWrongRecordIsRefused(t *testing.T) {
	stub := &stubReactions{setErr: reaction.ErrNotAllowed}
	handler := Routes(reactionDeps(stub, stubOwners{owner: "user-1"}))

	rec := doAsUserBody(t, handler, http.MethodPut, "/api/conversations/c1/messages/7/reaction", `{"reaction":"fire"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if payload := decodeError(t, rec); payload.Code != CodeReactionFailed {
		t.Fatalf("code = %q, want %q", payload.Code, CodeReactionFailed)
	}
}

// отказ хранилища остаётся внутренней ошибкой: пилюля не легла, но это не ошибка ввода
func TestReactionStoreFailureIsInternal(t *testing.T) {
	stub := &stubReactions{setErr: errors.New("connection refused")}
	handler := Routes(reactionDeps(stub, stubOwners{owner: "user-1"}))

	rec := doAsUserBody(t, handler, http.MethodPut, "/api/conversations/c1/messages/7/reaction", `{"reaction":"love"}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if payload := decodeError(t, rec); payload.Code != CodeInternal {
		t.Fatalf("code = %q, want %q", payload.Code, CodeInternal)
	}
}

// чужой диалог неотличим от несуществующего
func TestReactionInForeignConversationIsNotFound(t *testing.T) {
	stub := &stubReactions{}
	handler := Routes(reactionDeps(stub, stubOwners{owner: "another-user"}))

	rec := doAsUserBody(t, handler, http.MethodPut, "/api/conversations/c1/messages/7/reaction", `{"reaction":"love"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if len(stub.set) != 0 {
		t.Fatalf("foreign reaction is written: %v", stub.set)
	}
}

// без проверяющего владельца реакция не пишется: ошибка сборки не открывает чужие диалоги
func TestReactionWithoutOwnershipCheckIsRefused(t *testing.T) {
	stub := &stubReactions{}
	handler := Routes(reactionDeps(stub, nil))

	rec := doAsUserBody(t, handler, http.MethodPut, "/api/conversations/c1/messages/7/reaction", `{"reaction":"love"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if len(stub.set) != 0 {
		t.Fatalf("reaction is written without an ownership check: %v", stub.set)
	}
}

func TestReactionNeedsKnownCode(t *testing.T) {
	stub := &stubReactions{}
	handler := Routes(reactionDeps(stub, stubOwners{owner: "user-1"}))

	rec := doAsUserBody(t, handler, http.MethodPut, "/api/conversations/c1/messages/7/reaction", `{"reaction":"like"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if payload := decodeError(t, rec); payload.Code != CodeValidation {
		t.Fatalf("code = %q, want %q", payload.Code, CodeValidation)
	}
	if len(stub.set) != 0 {
		t.Fatalf("unknown reaction is written: %v", stub.set)
	}
}

func TestReactionNeedsPositiveSeq(t *testing.T) {
	stub := &stubReactions{}
	handler := Routes(reactionDeps(stub, stubOwners{owner: "user-1"}))

	rec := doAsUserBody(t, handler, http.MethodPut, "/api/conversations/c1/messages/0/reaction", `{"reaction":"love"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
}

func TestReactionRemovalIsIdempotent(t *testing.T) {
	stub := &stubReactions{}
	handler := Routes(reactionDeps(stub, stubOwners{owner: "user-1"}))

	for attempt := 0; attempt < 2; attempt++ {
		rec := doAsUserBody(t, handler, http.MethodDelete, "/api/conversations/c1/messages/7/reaction", "")
		if rec.Code != http.StatusNoContent {
			t.Fatalf("attempt %d: status = %d, body %s", attempt, rec.Code, rec.Body)
		}
	}
	if len(stub.deleted) != 2 {
		t.Fatalf("deleted = %v, want both removals to reach the store", stub.deleted)
	}
}

// без cookie реакции не ставятся и не снимаются
func TestReactionNeedsIdentity(t *testing.T) {
	stub := &stubReactions{}
	handler := Routes(reactionDeps(stub, stubOwners{owner: "user-1"}))

	rec := do(t, handler, http.MethodPut, "/api/conversations/c1/messages/7/reaction", `{"reaction":"love"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
}
