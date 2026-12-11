// Сквозной сценарий диалога на подставном провайдере: реплика, поток, история, перезагрузка.
package app

import (
	"context"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"

	"github.com/trash2bin/ai-character/internal/chat"
)

// на каждый ход один и тот же ответ, чтобы сценарий мог делать несколько реплик подряд
func scriptedApp(t *testing.T, answer string, turns int) *App {
	t.Helper()
	model := &llm.ScriptedClient{}
	for i := 0; i < turns; i++ {
		model.Responses = append(model.Responses, llm.Response{
			Message: core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "text", Text: answer}}},
		})
		model.Events = append(model.Events, []llm.StreamEvent{{Kind: core.EventText, Text: answer}})
	}
	return newTestApp(t, model)
}

// закрытый поток не даёт подписчика, закрывать нечего
func closeSub(sub *chat.Subscriber) {
	if sub != nil {
		sub.Close()
	}
}

func collect(t *testing.T, sub *chat.Subscriber) []chat.Event {
	t.Helper()
	var events []chat.Event
	timeout := time.After(10 * time.Second)
	for {
		select {
		case event, ok := <-sub.Events():
			if !ok {
				return events
			}
			events = append(events, event)
		case <-timeout:
			t.Fatal("stream did not close in time")
		}
	}
}

func TestConversationSurvivesReload(t *testing.T) {
	built := scriptedApp(t, "здравствуй", 1)
	ctx := context.Background()

	turn, err := built.Chat.Send(ctx, "u-1", "c-1", "привет")
	if err != nil {
		t.Fatalf("send: %v", err)
	}

	_, sub, reset, err := built.Chat.Subscribe(turn.SessionID, 0)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer closeSub(sub)
	live := collect(t, sub)
	if reset {
		t.Fatal("fresh stream asked for a reset")
	}
	if len(live) == 0 || live[0].ID != 1 {
		t.Fatalf("events start at %+v, want number one", live)
	}
	for i, event := range live {
		if event.ID != uint64(i+1) {
			t.Fatalf("event %d has number %d", i, event.ID)
		}
	}

	page, err := built.Chat.History(ctx, "u-1", "c-1", "", 30)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(page.Messages) != 2 {
		t.Fatalf("history = %d messages, want the question and the answer", len(page.Messages))
	}
	if page.Messages[0].Role != "user" || page.Messages[1].Role != "assistant" {
		t.Fatalf("roles = %s, %s", page.Messages[0].Role, page.Messages[1].Role)
	}
	if page.Messages[1].Text != "здравствуй" {
		t.Fatalf("answer = %q", page.Messages[1].Text)
	}
	if page.Messages[0].Seq >= page.Messages[1].Seq {
		t.Fatalf("numbers do not grow: %d, %d", page.Messages[0].Seq, page.Messages[1].Seq)
	}

	// перезагрузка страницы: тот же поток пересобирается с начала
	replay, again, reset, err := built.Chat.Subscribe(turn.SessionID, 0)
	if err != nil {
		t.Fatalf("resubscribe: %v", err)
	}
	defer closeSub(again)
	if reset {
		t.Fatal("replay asked for a reset")
	}
	if len(replay) != len(live) {
		t.Fatalf("replay = %d events, live = %d", len(replay), len(live))
	}

	// догон с номера, которого в буфере нет, просит пересобрать экран
	_, late, reset, err := built.Chat.Subscribe(turn.SessionID, 9999)
	if err != nil {
		t.Fatalf("late subscribe: %v", err)
	}
	defer closeSub(late)
	if !reset {
		t.Fatal("gap did not ask for a reset")
	}
	text, err := built.Chat.FinalText(ctx, turn.SessionID)
	if err != nil {
		t.Fatalf("final text: %v", err)
	}
	if text != "здравствуй" {
		t.Fatalf("final text = %q, want the answer from history", text)
	}
}

func TestSecondTurnKeepsTheSameConversation(t *testing.T) {
	built := scriptedApp(t, "здравствуй", 2)
	ctx := context.Background()

	first, err := built.Chat.Send(ctx, "u-1", "c-1", "первый")
	if err != nil {
		t.Fatalf("first send: %v", err)
	}
	_, firstSub, _, err := built.Chat.Subscribe(first.SessionID, 0)
	if err != nil {
		t.Fatalf("subscribe to the first turn: %v", err)
	}
	collect(t, firstSub)
	closeSub(firstSub)

	second, err := built.Chat.Send(ctx, "u-1", "c-1", "второй")
	if err != nil {
		t.Fatalf("second send: %v", err)
	}
	_, sub, _, err := built.Chat.Subscribe(second.SessionID, 0)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer closeSub(sub)
	collect(t, sub)

	page, err := built.Chat.History(ctx, "u-1", "c-1", "", 30)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(page.Messages) != 4 {
		t.Fatalf("history = %d messages, want two turns", len(page.Messages))
	}
	for i := 1; i < len(page.Messages); i++ {
		if page.Messages[i].Seq <= page.Messages[i-1].Seq {
			t.Fatalf("numbers are not increasing at %d", i)
		}
	}
}

func TestHistoryPagesWalkBackwards(t *testing.T) {
	built := scriptedApp(t, "здравствуй", 3)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		turn, err := built.Chat.Send(ctx, "u-1", "c-1", "реплика")
		if err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		_, sub, _, err := built.Chat.Subscribe(turn.SessionID, 0)
		if err != nil {
			t.Fatalf("subscribe %d: %v", i, err)
		}
		collect(t, sub)
		closeSub(sub)
	}

	seen := map[int64]bool{}
	cursor := ""
	for page := 0; page < 5; page++ {
		part, err := built.Chat.History(ctx, "u-1", "c-1", cursor, 2)
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		for _, message := range part.Messages {
			if seen[message.Seq] {
				t.Fatalf("message %d came twice", message.Seq)
			}
			seen[message.Seq] = true
		}
		if part.NextCursor == "" {
			break
		}
		cursor = part.NextCursor
	}
	if len(seen) != 6 {
		t.Fatalf("pages gave %d messages, want three turns of two", len(seen))
	}
}
