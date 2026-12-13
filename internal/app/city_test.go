// Тесты города в сборке приложения: таймзона жизни берётся из профиля, а не из окружения.
package app

import (
	"log/slog"
	"testing"
	"time"

	"github.com/trash2bin/ai-character/internal/city"
)

func TestLifeLocationComesFromTheCityProfile(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	location := lifeLocation(city.Profile{Slug: "spb", Timezone: "Europe/Moscow"}, log)
	if location.String() != "Europe/Moscow" {
		t.Fatalf("location = %q, want the profile zone", location)
	}
	// сервер живёт в UTC, город в UTC+1: слот считается по городу
	instant := time.Date(2026, time.March, 10, 23, 30, 0, 0, time.UTC)
	if got := instant.In(location).Hour(); got != 2 {
		t.Fatalf("hour in the city = %d, want 2", got)
	}
}

// до сида профиля нет: жизнь идёт по UTC, запуск не падает
func TestLifeLocationWithoutTheCityFallsBackToUTC(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	if got := lifeLocation(city.Profile{}, log); got != time.UTC {
		t.Fatalf("location = %q, want UTC", got)
	}
	if got := lifeLocation(city.Profile{Slug: "spb", Timezone: "Mars/Olympus"}, log); got != time.UTC {
		t.Fatalf("location = %q, want UTC for an unknown zone", got)
	}
}
