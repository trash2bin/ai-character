package chat

import (
	"testing"

	"github.com/trash2bin/agentygo/core"
)

func textEvent(text string) core.Event {
	return core.Event{Kind: core.EventText, Text: text}
}

func TestSubscribeReplaysMissedEvents(t *testing.T) {
	buf := newBuffer(10)
	for _, text := range []string{"a", "b", "c"} {
		buf.publish(textEvent(text))
	}

	replay, sub, reset := buf.subscribe(1)
	if reset {
		t.Fatal("reset for an id inside the buffer")
	}
	if len(replay) != 2 || replay[0].ID != 2 || replay[1].ID != 3 {
		t.Fatalf("replay = %+v", replay)
	}

	buf.publish(textEvent("d"))
	event := <-sub.Events()
	if event.ID != 4 || event.Data.Text != "d" {
		t.Fatalf("live event = %+v", event)
	}
	sub.Close()
}

func TestSubscribeFromStartAndCaughtUp(t *testing.T) {
	buf := newBuffer(10)
	buf.publish(textEvent("a"))

	replay, sub, reset := buf.subscribe(0)
	if reset || len(replay) != 1 {
		t.Fatalf("from start: reset=%v replay=%d", reset, len(replay))
	}
	sub.Close()

	replay, sub, reset = buf.subscribe(1)
	if reset || len(replay) != 0 {
		t.Fatalf("caught up: reset=%v replay=%d", reset, len(replay))
	}
	sub.Close()
}

func TestSubscribeResetsWhenGapCannotBeRestored(t *testing.T) {
	buf := newBuffer(3)
	for i := 0; i < 5; i++ {
		buf.publish(textEvent("x"))
	}
	for _, after := range []uint64{1, 99} {
		replay, sub, reset := buf.subscribe(after)
		if !reset {
			t.Fatalf("after %d: gap restored", after)
		}
		if len(replay) != 0 {
			t.Fatalf("after %d: reset streamed %d fragments", after, len(replay))
		}
		if sub == nil {
			t.Fatalf("after %d: no live stream", after)
		}
		sub.Close()
	}
}

func TestSlowSubscriberGetsGap(t *testing.T) {
	buf := newBuffer(1000)
	_, sub, _ := buf.subscribe(0)
	for i := 0; i < subscriberQueue+1; i++ {
		buf.publish(textEvent("x"))
	}
	if !sub.Gapped() {
		t.Fatal("slow subscriber kept up")
	}
	for range sub.Events() {
	}
}

func TestCloseEndsSubscribers(t *testing.T) {
	buf := newBuffer(10)
	buf.publish(textEvent("a"))
	_, sub, _ := buf.subscribe(1)
	buf.close()
	if _, open := <-sub.Events(); open {
		t.Fatal("closed buffer kept the subscriber open")
	}
	buf.publish(textEvent("b"))
	replay, late, reset := buf.subscribe(0)
	if late != nil || reset {
		t.Fatalf("late subscriber got live stream: reset=%v", reset)
	}
	if len(replay) != 1 {
		t.Fatalf("late subscriber replay = %d", len(replay))
	}
}
