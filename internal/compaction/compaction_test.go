// Тесты сборки контекста: границы бюджета, резка по реплике и оценка объёма.
package compaction

import (
	"strings"
	"testing"
	"time"

	"github.com/trash2bin/agentygo/core"
)

func message(role core.Role, text string) core.Message {
	return core.Message{Role: role, Parts: []core.Part{{Kind: "text", Text: text}}}
}

func TestTokensRoundUp(t *testing.T) {
	cases := map[string]int{
		"":           0,
		"a":          1,
		"ab":         1,
		"abc":        1,
		"abcd":       2,
		"привет":     2,
		"привет мир": 4,
	}
	for text, want := range cases {
		if got := Tokens(text); got != want {
			t.Fatalf("Tokens(%q) = %d, want %d", text, got, want)
		}
	}
}

func TestTailStopsAtMessageCount(t *testing.T) {
	messages := []core.Message{
		message(core.RoleUser, "один"),
		message(core.RoleAssistant, "два"),
		message(core.RoleUser, "три"),
		message(core.RoleAssistant, "четыре"),
	}
	tail := Tail(messages, 2, 1000)
	if len(tail) != 2 || Text(tail[0]) != "три" {
		t.Fatalf("tail = %v", tail)
	}
}

func TestTailStopsAtBudget(t *testing.T) {
	long := strings.Repeat("я", 300)
	messages := []core.Message{
		message(core.RoleUser, long),
		message(core.RoleAssistant, "коротко"),
		message(core.RoleUser, long),
	}
	// бюджет вмещает одно длинное сообщение и не вмещает второе
	tail := Tail(messages, 20, 150)
	if len(tail) != 2 || Text(tail[1]) != long || Text(tail[0]) != "коротко" {
		t.Fatalf("tail = %v", tail)
	}
}

// одно сообщение больше бюджета всё равно попадает в хвост
func TestTailKeepsTheNewestMessageAboveTheBudget(t *testing.T) {
	long := strings.Repeat("я", 3000)
	messages := []core.Message{message(core.RoleUser, "старое"), message(core.RoleAssistant, long)}
	tail := Tail(messages, 4, 10)
	if len(tail) != 1 || Text(tail[0]) != long {
		t.Fatalf("tail = %d messages", len(tail))
	}
}

func TestTailNeverStartsWithToolResult(t *testing.T) {
	call := core.Message{Role: core.RoleAssistant, Parts: []core.Part{{Kind: "tool_call", ToolCall: &core.ToolCall{ID: "1", Name: "set_mood"}}}}
	messages := []core.Message{
		message(core.RoleUser, "старое"),
		call,
		message(core.RoleTool, "результат"),
		message(core.RoleUser, "свежее"),
		message(core.RoleAssistant, "ответ"),
	}
	// резка перед результатом инструмента недопустима: хвост начинается с реплики человека
	tail := Tail(messages, 3, 1000)
	if len(tail) != 2 || tail[0].Role != core.RoleUser || Text(tail[0]) != "свежее" {
		t.Fatalf("tail = %v", tail)
	}
	// хвост из одних ответов персонажа допустим: это не разорванная пара
	assistantOnly := Tail([]core.Message{message(core.RoleAssistant, "привет")}, 5, 1000)
	if len(assistantOnly) != 1 {
		t.Fatalf("assistant-only tail = %v", assistantOnly)
	}
}

func TestEstimateCountsEverythingThatGoesToTheModel(t *testing.T) {
	body := strings.Repeat("я", 30)
	summary := &Summary{Narrative: body}
	tail := []core.Message{message(core.RoleUser, body)}
	want := Tokens(body) + Tokens(SummaryText(*summary)) + Tokens(body)
	if got := Estimate(body, summary, tail); got != want {
		t.Fatalf("estimate = %d, want %d", got, want)
	}
	// заметки приходят внутри промпта: второй раз они не считаются
	if got := Estimate(body, nil, nil); got != Tokens(body) {
		t.Fatalf("prompt-only estimate = %d", got)
	}
}

// сводка всегда влезает в свой предел, иначе проверка «сжатие поможет» врёт
func TestSummaryReserveCoversTheLimit(t *testing.T) {
	settings := testSettings()
	reserve := SummaryReserve(settings)
	if reserve < Tokens(strings.Repeat("я", settings.MaxNarrative)) {
		t.Fatalf("reserve %d is below the narrative limit", reserve)
	}
}

func TestAssemblePutsTheSummaryFirst(t *testing.T) {
	summary := Summary{Narrative: "было дело", OpenThreads: []Thread{{Text: "обещала рассказать", Status: "open", SinceSeq: 3}}}
	messages := Assemble(&summary, []core.Message{message(core.RoleUser, "привет")})
	if len(messages) != 2 || messages[0].Role != core.RoleSystem {
		t.Fatalf("messages = %v", messages)
	}
	text := Text(messages[0])
	for _, want := range []string{"было дело", "обещала рассказать"} {
		if !strings.Contains(text, want) {
			t.Fatalf("summary message has no %q", want)
		}
	}
	if messages[1].Role != core.RoleUser {
		t.Fatal("tail is not after the summary")
	}
}

func TestAssembleWithoutSummaryKeepsTheTail(t *testing.T) {
	messages := Assemble(nil, []core.Message{message(core.RoleUser, "привет")})
	if len(messages) != 1 {
		t.Fatalf("messages = %d", len(messages))
	}
}

func TestNoteLinesKeepTheOrderAndTheLimit(t *testing.T) {
	notes := []Note{{Text: "первая"}, {Text: "вторая"}, {Text: "третья"}}
	lines := NoteLines(notes, 2)
	if len(lines) != 2 || lines[0] != "вторая" || lines[1] != "третья" {
		t.Fatalf("lines = %v", lines)
	}
}

func TestSettingsMustAgree(t *testing.T) {
	valid := Settings{
		SoftTokens: 30000, HardTokens: 40000,
		TailMessages: 20, TailBudgetTokens: 10000,
		MaxNotes: 20, MaxThreads: 10, MaxNarrative: 1200,
		Idle: 30 * time.Minute, Tick: 5 * time.Minute,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid settings are rejected: %v", err)
	}
	broken := map[string]Settings{
		"tail above half of soft": func() Settings {
			s := valid
			s.TailBudgetTokens = 20000
			return s
		}(),
		"hard below soft plus tail": func() Settings {
			s := valid
			s.HardTokens = 35000
			return s
		}(),
		"no tail limit": func() Settings {
			s := valid
			s.TailMessages = 0
			return s
		}(),
	}
	for name, settings := range broken {
		if err := settings.Validate(); err == nil {
			t.Fatalf("%s is accepted", name)
		}
	}
}
