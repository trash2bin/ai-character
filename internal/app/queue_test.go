// Сквозные сценарии очереди реплик: несколько подряд, рестарт процесса и состояние без сессий.
package app

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"

	"github.com/trash2bin/ai-character/internal/dbtest"
)

// провайдер отвечает по сценарию: на каждый ход свой ответ
func answersClient(answers ...string) llm.Client {
	model := &llm.ScriptedClient{}
	for _, answer := range answers {
		model.Responses = append(model.Responses, llm.Response{Message: core.Message{
			Role:  core.RoleAssistant,
			Parts: []core.Part{{Kind: "text", Text: answer}},
		}})
		model.Events = append(model.Events, []llm.StreamEvent{{Kind: core.EventText, Text: answer}})
	}
	return model
}

// приложение над готовым пулом: перезапуск процесса в тесте это второе приложение
func appOnPool(t *testing.T, pool *pgxpool.Pool, client llm.Client) *App {
	t.Helper()
	built, err := New(Deps{Config: testConfig(), Pool: pool, Log: slog.New(slog.DiscardHandler), Client: client})
	if err != nil {
		t.Fatalf("assemble app: %v", err)
	}
	seedCanon(t, built)
	return built
}

// несколько реплик подряд: накопленные уходят в лог по порядку и получают один ответ
func TestQueuedRepliesReachTheLogInOrder(t *testing.T) {
	built := appOnPool(t, dbtest.Pool(t), answersClient("первый", "второй"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	built.Chat.QueueTick = 20 * time.Millisecond
	go built.Chat.RunQueue(ctx)

	first, err := built.Chat.Send(ctx, "u-three", "c-three", "раз")
	if err != nil {
		t.Fatalf("send first: %v", err)
	}
	if first.Queued {
		t.Fatal("the first reply was queued although the dialog was free")
	}
	for _, text := range []string{"два", "три"} {
		turn, err := built.Chat.Send(ctx, "u-three", "c-three", text)
		if err != nil {
			t.Fatalf("send %q: %v", text, err)
		}
		if !turn.Queued {
			t.Fatalf("turn for %q = %+v, want a queued reply", text, turn)
		}
	}

	deadline := time.Now().Add(15 * time.Second)
	for {
		history, err := built.Store.LoadHistory(ctx, "c-three")
		if err != nil {
			t.Fatalf("load history: %v", err)
		}
		lines := dialogMessages(history)
		if len(lines) == 5 {
			want := []string{"раз", "первый", "два", "три", "второй"}
			for index, message := range lines {
				if message.Parts[0].Text != want[index] {
					t.Fatalf("line %d = %q, want %q", index, message.Parts[0].Text, want[index])
				}
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued replies are not answered: %+v", lines)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// реплика, принятая до перезапуска, получает ответ в новом процессе
func TestQueuedReplySurvivesRestart(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	built := appOnPool(t, pool, answersClient("ответ после перезапуска"))
	built.Jobs.Busy.Enter("c-restart")
	if _, err := built.Chat.Send(ctx, "u-restart", "c-restart", "переживи перезапуск"); err != nil {
		t.Fatalf("send queued: %v", err)
	}
	built.Jobs.Busy.Leave("c-restart")

	restarted := appOnPool(t, pool, answersClient("ответ после перезапуска"))
	restarted.Chat.QueueTick = 20 * time.Millisecond
	go restarted.Chat.RunQueue(ctx)

	deadline := time.Now().Add(15 * time.Second)
	for {
		history, err := restarted.Store.LoadHistory(ctx, "c-restart")
		if err != nil {
			t.Fatalf("load history: %v", err)
		}
		answered := false
		for _, message := range dialogMessages(history) {
			if message.Role == core.RoleUser && message.Parts[0].Text == "переживи перезапуск" {
				answered = true
			}
		}
		if answered {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued reply was lost after restart: %+v", dialogMessages(history))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// у диалога с одной первой репликой сессий нет, но очередь в состоянии видна
func TestStateCountsQueueWithoutSessions(t *testing.T) {
	built := appOnPool(t, dbtest.Pool(t), answersClient("ответ"))
	ctx := context.Background()
	if _, err := built.Chat.Opening(ctx, "u-empty", "c-empty"); err != nil {
		t.Fatalf("opening: %v", err)
	}
	built.Jobs.Busy.Enter("c-empty")
	if _, err := built.Chat.Send(ctx, "u-empty", "c-empty", "ау"); err != nil {
		t.Fatalf("send: %v", err)
	}

	state, err := built.Chat.State(ctx, "u-empty", "c-empty")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state.Queued != 1 {
		t.Fatalf("queued = %d, want 1", state.Queued)
	}
	built.Jobs.Busy.Leave("c-empty")
}
