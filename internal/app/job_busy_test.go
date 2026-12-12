// Связка «вложенный прогон → очередь»: пока задача идёт, реплики ждут ответа.
package app

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"

	"github.com/trash2bin/ai-character/internal/jobs"
)

// gatedClient держит первый ответ, пока тест не проверит занятость.
type gatedClient struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (c *gatedClient) Stream(ctx context.Context, _ llm.Request, _ func(llm.StreamEvent) error) (llm.Response, error) {
	c.once.Do(func() { close(c.entered) })
	select {
	case <-c.release:
	case <-ctx.Done():
		return llm.Response{}, ctx.Err()
	}
	return llm.Response{Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{
		Kind:     "tool_call",
		ToolCall: &core.ToolCall{ID: "c1", Name: "submit_summary", Arguments: json.RawMessage(`{"text":"кратко"}`)},
	}}}}, nil
}

func TestNestedRunBlocksInputUntilItFinishes(t *testing.T) {
	model := &gatedClient{entered: make(chan struct{}), release: make(chan struct{})}
	built := newTestApp(t, model)
	ctx := context.Background()

	done := make(chan error, 1)
	go func() {
		_, err := built.Jobs.Run(ctx, jobs.Spec{
			Kind:           "summary",
			ConversationID: "c-job",
			Prompt:         "Собери сводку.",
			Result: jobs.ResultSpec{
				Name:          "submit_summary",
				Description:   "Отдать готовую сводку.",
				Schema:        json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`),
				TimeoutMillis: 5000,
			},
		})
		done <- err
	}()

	select {
	case <-model.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the job never started")
	}

	turn, err := built.Chat.Send(ctx, "u-1", "c-job", "привет")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if !turn.Queued {
		t.Fatalf("turn = %+v, want the reply queued while the job runs", turn)
	}
	if !built.Jobs.Busy.Is("c-job") {
		t.Fatal("the running job is not marked as busy")
	}

	close(model.release)
	if err := <-done; err != nil {
		t.Fatalf("job: %v", err)
	}

	if built.Jobs.Busy.Is("c-job") {
		t.Fatal("input is still blocked after the job")
	}
	if _, err := built.Chat.Send(ctx, "u-1", "c-job", "привет"); err != nil {
		t.Fatalf("send after the job: %v", err)
	}
}
