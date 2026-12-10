package tools

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"

	"github.com/trash2bin/agentygo/core"
)

// recorder общий для теста: он показывает, в чей диалог попал вызов.
type recorder struct {
	mu     sync.Mutex
	owners []string
}

func (r *recorder) add(owner string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.owners = append(r.owners, owner)
}

func (r *recorder) taken() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.owners)
}

type note struct {
	mark func()
}

func (n note) Def() core.ToolDef {
	return core.ToolDef{
		Name:          "note",
		Description:   "Записать заметку в диалог.",
		InputSchema:   json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`),
		TimeoutMillis: 5000,
	}
}

func (n note) Execute(context.Context, json.RawMessage) (json.RawMessage, error) {
	n.mark()
	return json.RawMessage(`{"ok":true}`), nil
}

func TestProvidersKeepSessionsApart(t *testing.T) {
	seen := &recorder{}
	factory := NewFactory(func(ref core.SessionRef) Handler {
		return note{mark: func() { seen.add(ref.UserID) }}
	})
	first := factory.Provider(core.SessionRef{SessionID: "s-1", UserID: "u-1", ConversationID: "c-1"})
	second := factory.Provider(core.SessionRef{SessionID: "s-2", UserID: "u-2", ConversationID: "c-2"})
	var group sync.WaitGroup
	for range 20 {
		group.Add(2)
		go func() {
			defer group.Done()
			if _, err := first.Execute(context.Background(), "note", json.RawMessage(`{"text":"a"}`)); err != nil {
				t.Errorf("first provider: %v", err)
			}
		}()
		go func() {
			defer group.Done()
			if _, err := second.Execute(context.Background(), "note", json.RawMessage(`{"text":"b"}`)); err != nil {
				t.Errorf("second provider: %v", err)
			}
		}()
	}
	group.Wait()
	counts := make(map[string]int)
	for _, owner := range seen.taken() {
		counts[owner]++
	}
	if counts["u-1"] != 20 || counts["u-2"] != 20 {
		t.Fatalf("calls landed on wrong sessions: %v", counts)
	}
}

func TestDiscoverIsSortedAndExecuteRejectsUnknown(t *testing.T) {
	factory := NewFactory(
		func(core.SessionRef) Handler { return note{mark: func() {}} },
		func(core.SessionRef) Handler { return other{} },
	)
	provider := factory.Provider(core.SessionRef{SessionID: "s-1", UserID: "u-1", ConversationID: "c-1"})
	definitions, err := provider.Discover(context.Background(), nil)
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	names := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		names = append(names, definition.Name)
	}
	if !slices.IsSorted(names) {
		t.Fatalf("definitions are not sorted: %v", names)
	}
	if _, err := provider.Execute(context.Background(), "missing", json.RawMessage(`{}`)); err == nil {
		t.Fatal("unknown tool was executed")
	}
}

type other struct{}

func (other) Def() core.ToolDef {
	return core.ToolDef{
		Name:          "another",
		Description:   "Второй тул.",
		InputSchema:   json.RawMessage(`{"type":"object"}`),
		TimeoutMillis: 5000,
	}
}

func (other) Execute(context.Context, json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{"ok":true}`), nil
}
