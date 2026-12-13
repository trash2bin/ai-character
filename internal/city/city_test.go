// Тесты профиля города: таймзона из справочника и пустой профиль до сида.
package city

import (
	"testing"
	"time"
)

func TestLocationComesFromTheProfile(t *testing.T) {
	profile := Profile{Slug: "spb", Timezone: "Europe/Moscow"}
	location, err := profile.Location()
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	if location.String() != "Europe/Moscow" {
		t.Fatalf("location = %q, want the profile zone", location)
	}
	// сервер в UTC, город в UTC+1: «сейчас» считается по городу
	instant := time.Date(2026, time.March, 10, 23, 30, 0, 0, time.UTC)
	if got := instant.In(location).Hour(); got != 2 {
		t.Fatalf("hour in the city = %d, want 2", got)
	}
}

func TestEmptyProfileFallsBackToUTC(t *testing.T) {
	location, err := Profile{}.Location()
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	if location != time.UTC {
		t.Fatalf("location = %q, want UTC", location)
	}
	if !(Profile{}).Empty() {
		t.Fatal("empty profile is not recognised")
	}
}

func TestUnknownZoneIsAnError(t *testing.T) {
	if _, err := (Profile{Slug: "spb", Timezone: "Mars/Olympus"}).Location(); err == nil {
		t.Fatal("unknown zone accepted")
	}
}

// заглушка миграции не считается загруженным профилем: иначе жизнь молча живёт по UTC
func TestProfileWithoutTheSeedIsEmpty(t *testing.T) {
	profile := Profile{Slug: "spb", Name: "Санкт-Петербург"}
	if !profile.Empty() {
		t.Fatal("profile without a country and a zone is taken for seeded")
	}
	seeded := Profile{Slug: "spb", Name: "Санкт-Петербург", Country: "Россия", Timezone: "Europe/Moscow", Language: "ru"}
	if seeded.Empty() {
		t.Fatal("seeded profile is taken for empty")
	}
}
