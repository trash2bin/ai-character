// Тесты фонового тика: обход диалогов по курсору и сброс на короткой странице.
package compaction

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"
)

type pagedStore struct {
	fakeStore
	conversations []IdleConversation
	asked         []IdleCursor
}

func (p *pagedStore) IdleConversations(_ context.Context, _ time.Time, after IdleCursor, limit int) ([]IdleConversation, error) {
	p.mu.Lock()
	p.asked = append(p.asked, after)
	p.mu.Unlock()
	page := make([]IdleConversation, 0, limit)
	for _, conversation := range p.conversations {
		if conversation.UpdatedAtMillis < after.UpdatedAtMillis {
			continue
		}
		if conversation.UpdatedAtMillis == after.UpdatedAtMillis && conversation.ID <= after.ID {
			continue
		}
		page = append(page, conversation)
		if len(page) == limit {
			break
		}
	}
	return page, nil
}

func TestTickWalksAllIdleDialogs(t *testing.T) {
	store := &pagedStore{}
	// больше одной страницы: без курсора тик смотрел бы только первые строки
	total := tickBatch + 5
	for i := 0; i < total; i++ {
		store.conversations = append(store.conversations, IdleConversation{
			ID:              "c-" + string(rune('a'+i%26)) + string(rune('a'+i/26)),
			UpdatedAtMillis: int64(i + 1),
		})
	}
	settings := testSettings()
	settings.Idle = time.Minute
	service := newService(store, &fakeRunner{}, settings)
	worker := &Worker{Service: service, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.Background()

	worker.once(ctx)
	first := len(store.asked)
	if first != 1 {
		t.Fatalf("first tick asked %d pages", first)
	}
	worker.once(ctx)
	if len(store.asked) != 2 {
		t.Fatalf("second tick asked %d pages", len(store.asked))
	}
	if store.asked[1] == (IdleCursor{}) {
		t.Fatal("second page started from the beginning")
	}
	// вторая страница короткая: обход закончен, курсор сброшен
	if worker.cursorNow() != (IdleCursor{}) {
		t.Fatalf("cursor is not reset after the last page: %+v", worker.cursorNow())
	}
	// следующий тик снова начинает сначала
	worker.once(ctx)
	if store.asked[2] != (IdleCursor{}) {
		t.Fatalf("third tick started at %+v", store.asked[2])
	}
}
