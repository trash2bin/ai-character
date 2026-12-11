// Тесты публикации: одно сообщение на событие, схлопнутая строка и отказ без публикаций.
package life

import (
	"context"
	"strings"
	"testing"
	"time"
)

type fakeWriter struct {
	messages []Publication
	seen     map[string]bool
	marked   []string
}

func newFakeWriter() *fakeWriter {
	return &fakeWriter{seen: map[string]bool{}}
}

func (f *fakeWriter) AppendMachineMessage(_ context.Context, _ string, publication Publication) (int64, bool, error) {
	if f.seen[publication.SourceRef] {
		return 0, false, nil
	}
	f.seen[publication.SourceRef] = true
	f.messages = append(f.messages, publication)
	return int64(len(f.messages)), true, nil
}

func (f *fakeWriter) MarkPublished(_ context.Context, _ string, occurrence Occurrence) error {
	f.marked = append(f.marked, occurrence.EventID)
	return nil
}

func occurrence(id, slot, text string) Occurrence {
	parsed, _ := time.Parse(time.RFC3339, slot)
	return Occurrence{EventID: id, SlotAt: parsed, Text: text}
}

func TestPublishWritesOneMessagePerEvent(t *testing.T) {
	writer := newFakeWriter()
	publisher := &Publisher{Store: writer}
	published := []Occurrence{
		occurrence("a", "2026-03-04T10:00:00Z", "Вывезли кресла. Стало гулко."),
		occurrence("b", "2026-03-04T11:00:00Z", "Марина принесла пылесос."),
	}
	written, err := publisher.Publish(context.Background(), "conv-1", published, nil)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if written != 2 || len(writer.messages) != 2 {
		t.Fatalf("written %d, messages %d", written, len(writer.messages))
	}
	if writer.messages[0].Text != published[0].Text || writer.messages[0].EventID != "a" {
		t.Fatalf("first message = %+v", writer.messages[0])
	}
	if writer.messages[0].SourceRef != "life:a@2026-03-04T10:00:00Z" {
		t.Fatalf("source ref = %q", writer.messages[0].SourceRef)
	}
}

func TestPublishIsIdempotent(t *testing.T) {
	writer := newFakeWriter()
	publisher := &Publisher{Store: writer}
	published := []Occurrence{occurrence("a", "2026-03-04T10:00:00Z", "Вывезли кресла.")}
	if _, err := publisher.Publish(context.Background(), "conv-1", published, nil); err != nil {
		t.Fatalf("first: %v", err)
	}
	written, err := publisher.Publish(context.Background(), "conv-1", published, nil)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if written != 0 || len(writer.messages) != 1 {
		t.Fatalf("written %d, messages %d", written, len(writer.messages))
	}
}

func TestPublishCollapsesTheRestIntoOneLine(t *testing.T) {
	writer := newFakeWriter()
	publisher := &Publisher{Store: writer}
	published := []Occurrence{occurrence("a", "2026-03-04T10:00:00Z", "Вывезли кресла.")}
	collapsed := []Occurrence{
		occurrence("b", "2026-03-04T11:00:00Z", "Марина принесла пылесос. Чистили до трёх."),
		occurrence("c", "2026-03-04T12:00:00Z", "Открыли второй зал! Он полупустой."),
		occurrence("d", "2026-03-04T13:00:00Z", "Кот захромал."),
		occurrence("e", "2026-03-04T14:00:00Z", "Плёнку нашли в подвале."),
	}
	written, err := publisher.Publish(context.Background(), "conv-1", published, collapsed)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if written != 2 || len(writer.messages) != 2 {
		t.Fatalf("written %d, messages %d", written, len(writer.messages))
	}
	line := writer.messages[1]
	if !strings.HasPrefix(line.Text, collapsedIntro) || line.EventID != "" {
		t.Fatalf("collapsed message = %+v", line)
	}
	if strings.Count(line.Text, ";") != collapsedLimit-1 {
		t.Fatalf("line keeps %d phrases: %q", strings.Count(line.Text, ";")+1, line.Text)
	}
	if strings.Contains(line.Text, "Плёнку") {
		t.Fatalf("line is not capped: %q", line.Text)
	}
}

func TestPublishSkipsTheLineWhenNothingWasPublished(t *testing.T) {
	writer := newFakeWriter()
	publisher := &Publisher{Store: writer}
	written, err := publisher.Publish(context.Background(), "conv-1", nil, []Occurrence{occurrence("b", "2026-03-04T11:00:00Z", "Кот захромал.")})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if written != 0 || len(writer.messages) != 0 {
		t.Fatalf("written %d, messages %d", written, len(writer.messages))
	}
}

func TestCollapsedLineIsCutByLength(t *testing.T) {
	long := strings.Repeat("слово ", 200)
	line := collapsedLine([]Occurrence{occurrence("a", "2026-03-04T10:00:00Z", long)})
	if len([]rune(line)) > collapsedLength {
		t.Fatalf("line is %d runes", len([]rune(line)))
	}
	if !strings.HasSuffix(line, "…") {
		t.Fatalf("line is not marked as cut: %q", line)
	}
}

// схлопнутые события закрываются строкой остатка, а не своими сообщениями
func TestCollapsedEventsAreMarkedWithoutTheirOwnMessages(t *testing.T) {
	writer := newFakeWriter()
	publisher := &Publisher{Store: writer}
	occurred := []Occurrence{
		{EventID: "a", SlotAt: time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC), Text: "Плёнку сдали.", TellUser: true},
		{EventID: "b", SlotAt: time.Date(2026, 3, 4, 11, 0, 0, 0, time.UTC), Text: "Кот захромал.", TellUser: true},
		{EventID: "c", SlotAt: time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC), Text: "Смена кончилась.", TellUser: true},
	}
	published, collapsed := Split(occurred, 1)
	written, err := publisher.Publish(context.Background(), "conv-1", published, collapsed)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if written != 2 || len(writer.messages) != 2 {
		t.Fatalf("written %d, messages %d, want one event and one line", written, len(writer.messages))
	}
	if len(writer.marked) != 2 {
		t.Fatalf("marked %v, want the two collapsed events", writer.marked)
	}
}
