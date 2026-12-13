// Справочник мира персонажа: профиль города и его места.
package city

import (
	"fmt"
	"time"
)

// описывает город персонажа: название, страну, таймзону и язык.
type Profile struct {
	Slug     string
	Name     string
	Country  string
	Timezone string
	Language string
}

// сообщает, что профиль не заполнен сидом: пустые страна и таймзона это заглушка миграции.
func (p Profile) Empty() bool {
	return p.Slug == "" || p.Name == "" || p.Country == "" || p.Timezone == ""
}

// отдаёт таймзону профиля: без неё расчёты времени идут по UTC.
func (p Profile) Location() (*time.Location, error) {
	if p.Timezone == "" {
		return time.UTC, nil
	}
	location, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return nil, fmt.Errorf("city %s: timezone %q: %w", p.Slug, p.Timezone, err)
	}
	return location, nil
}

// отбирает места: пустые поля значат «любой тип» и «любой район».
type PlaceFilter struct {
	Kind     string
	District string
}

// это место города: кафе, парк, работа, транспорт, дом.
type Place struct {
	ID   string
	Name string
	Kind string
	// District это название района для человека, DistrictSlug адресует его в справочнике
	District     string
	DistrictSlug string
}
