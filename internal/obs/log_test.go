// Тесты логгера: отказ на неизвестном уровне и отсутствие текста переписки в выводе.
// Проверяют верхние атрибуты, атрибуты из With и вложенные map.
package obs

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestNewRejectsUnknownLevel(t *testing.T) {
	if _, err := New("loud", &bytes.Buffer{}); err == nil {
		t.Fatal("want error")
	}
}

func TestConversationTextNeverReachesLog(t *testing.T) {
	var buf bytes.Buffer
	log, err := New("debug", &buf)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	const secret = "я боюсь стоматологов и живу на Петроградской"
	log.Info("turn finished",
		"text", secret,
		"message", secret,
		"content", secret,
		"prompt", secret,
		"session_id", "s-1",
	)
	if strings.Contains(buf.String(), secret) {
		t.Fatalf("log contains conversation text: %s", buf.String())
	}
	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("json: %v", err)
	}
	if line["text_len"] == nil || line["session_id"] != "s-1" {
		t.Fatalf("unexpected fields: %v", line)
	}
}

func TestWithAttrsAreRedacted(t *testing.T) {
	var buf bytes.Buffer
	log, err := New("info", &buf)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	log.With("prompt", "секретный промпт").Info("assembled")
	if strings.Contains(buf.String(), "секретный промпт") {
		t.Fatalf("log contains prompt: %s", buf.String())
	}
	if !strings.Contains(buf.String(), "prompt_len") {
		t.Fatalf("missing replacement field: %s", buf.String())
	}
}

func TestGroupedAttrsAreRedacted(t *testing.T) {
	var buf bytes.Buffer
	log, err := New("info", &buf)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	log.Info("turn", "payload", map[string]any{"reply": "тайный ответ"})
	if strings.Contains(buf.String(), "тайный ответ") {
		t.Fatalf("log contains reply: %s", buf.String())
	}
}
