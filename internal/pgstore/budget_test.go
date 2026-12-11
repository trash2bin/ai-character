// Бюджеты по типу пользователя: диалог, задание и сводка получают разные лимиты.
package pgstore

import (
	"context"
	"log/slog"
	"testing"

	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/jobs"
)

func TestBudgetsDependOnTheCaller(t *testing.T) {
	store := New(nil, slog.New(slog.DiscardHandler), core.Budget{MaxTurns: 9}, core.Budget{MaxTurns: 3})
	store.SetSummaryBudget(core.Budget{MaxTurns: 5})
	cases := map[string]int{
		"u-1":                                9,
		jobs.UserID("life", "c1"):            3,
		jobs.UserID("compaction", "c1"):      5,
		jobs.UserID("compaction-hint", "c1"): 5,
	}
	for userID, want := range cases {
		budget, err := store.ResolveBudget(context.Background(), userID)
		if err != nil {
			t.Fatalf("%s: %v", userID, err)
		}
		if budget.MaxTurns != want {
			t.Fatalf("%s: turns = %d, want %d", userID, budget.MaxTurns, want)
		}
	}
}
