// Тесты тулов памяти: схема без полей скоупа и правильный скоуп у поиска по миру.
package memory

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/tools"
)

type recordingSearcher struct {
	scope string
	kinds []Kind
	query string
}

func (r *recordingSearcher) Search(_ context.Context, scope string, kinds []Kind, query string, _ int) ([]Hit, error) {
	r.scope, r.kinds, r.query = scope, kinds, query
	return nil, nil
}

func ref() core.SessionRef {
	return core.SessionRef{SessionID: "s1", UserID: "u1", ConversationID: "c1"}
}

// личный поиск идёт по записям человека, поиск по миру не сужается до человека
func TestSearchToolsTakeTheScopeFromTheSession(t *testing.T) {
	searcher := &recordingSearcher{}
	if _, err := NewSearchTool(searcher, 3)(ref()).Execute(context.Background(), json.RawMessage(`{"query":"кофе"}`)); err != nil {
		t.Fatalf("archive search: %v", err)
	}
	if searcher.scope != "u1" {
		t.Fatalf("archive scope = %q", searcher.scope)
	}
	for _, kind := range searcher.kinds {
		if kind == KindLore {
			t.Fatalf("archive search asks for lore: %v", searcher.kinds)
		}
	}

	if _, err := NewLoreTool(searcher, 3)(ref()).Execute(context.Background(), json.RawMessage(`{"query":"кабина"}`)); err != nil {
		t.Fatalf("lore search: %v", err)
	}
	if searcher.scope != "" {
		t.Fatalf("lore scope = %q, want no scope", searcher.scope)
	}
	if len(searcher.kinds) != 1 || searcher.kinds[0] != KindLore {
		t.Fatalf("lore kinds = %v", searcher.kinds)
	}
}

// поля пользователя в схеме нет: модель не может попросить чужое
func TestSearchSchemaHasNoScopeFields(t *testing.T) {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(searchSchema, &schema); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	for _, forbidden := range []string{"user_id", "conversation_id", "scope"} {
		if _, ok := schema.Properties[forbidden]; ok {
			t.Fatalf("schema exposes %q", forbidden)
		}
	}
	searcher := &recordingSearcher{}
	_, err := NewSearchTool(searcher, 3)(ref()).Execute(context.Background(),
		json.RawMessage(`{"query":"кофе","user_id":"u2"}`))
	if err == nil || !strings.Contains(err.Error(), "arguments") {
		t.Fatalf("error = %v, want the extra field rejected", err)
	}
}

// без диалога память не работает: писать и искать негде
func TestMemoryToolsNeedADialog(t *testing.T) {
	searcher := &recordingSearcher{}
	handler := NewSearchTool(searcher, 3)(core.SessionRef{UserID: "u1"})
	if _, err := handler.Execute(context.Background(), json.RawMessage(`{"query":"кофе"}`)); err == nil {
		t.Fatal("search outside a dialog is allowed")
	}
	writer := NewWriteTool(&Writer{Store: validStore()}, 3)(core.SessionRef{UserID: "u1"})
	if _, err := writer.Execute(context.Background(), json.RawMessage(`{"subject":"user","property":"p","value":"v","importance":3}`)); err == nil {
		t.Fatal("write outside a dialog is allowed")
	}
}

// лимит вызовов объявлен в самом туле: ядро иначе возьмёт лимит турнов
func TestWriteToolDeclaresItsCallLimit(t *testing.T) {
	handler := NewWriteTool(&Writer{Store: validStore()}, 5)(ref())
	definition := handler.Def()
	if definition.CallLimit == nil || *definition.CallLimit != 5 {
		t.Fatalf("call limit = %v, want 5", definition.CallLimit)
	}
	if definition.MaxArgumentsBytes <= 0 {
		t.Fatal("arguments limit is not declared")
	}
	// у поиска тоже объявлен лимит: без него ядро считает тул по лимиту турнов
	for _, handler := range []tools.Handler{
		NewSearchTool(&recordingSearcher{}, 5)(ref()),
		NewLoreTool(&recordingSearcher{}, 5)(ref()),
	} {
		limit := handler.Def().CallLimit
		if limit == nil || *limit != 5 {
			t.Fatalf("%s call limit = %v, want 5", handler.Def().Name, limit)
		}
	}
}
