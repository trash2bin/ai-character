// Разбор черновика города: профиль, места и источники новостей из docs/seed/city.yaml.
package seed

import (
	"errors"
	"fmt"
	"time"

	"github.com/trash2bin/ai-character/internal/city"
)

type cityFile struct {
	City struct {
		Slug     string `yaml:"slug"`
		Name     string `yaml:"name"`
		Country  string `yaml:"country"`
		Timezone string `yaml:"timezone"`
		Language string `yaml:"language"`
	} `yaml:"city"`
	Districts []struct {
		Slug string `yaml:"slug"`
		Name string `yaml:"name"`
	} `yaml:"districts"`
	Places []struct {
		Slug     string `yaml:"slug"`
		District string `yaml:"district"`
		Kind     string `yaml:"kind"`
		Name     string `yaml:"name"`
	} `yaml:"places"`
	Sources []struct {
		Slug     string `yaml:"slug"`
		Name     string `yaml:"name"`
		Level    string `yaml:"level"`
		Language string `yaml:"language"`
		URL      string `yaml:"url"`
		Active   *bool  `yaml:"active"`
	} `yaml:"news_sources"`
}

// тип места перечислен в спеке: опечатка в нём иначе прошла бы молча.
var kindAllowed = map[string]bool{
	"cafe": true, "park": true, "work": true, "transport": true, "home": true, "other": true,
}

// City это разобранный сид: профиль города, его места и источники новостей.
type City struct {
	Profile city.Profile
	Places  []city.Place
	Sources []Source
}

// источник новостей из профиля города: адрес ленты и уровень, другого способа доступа нет.
type Source struct {
	ID       string
	Name     string
	Level    string
	Language string
	URL      string
	Active   bool
}

// читает профиль города, места и источники: без города справочник не грузится.
func LoadCity(path string) (City, error) {
	var file cityFile
	if err := decode(path, &file); err != nil {
		return City{}, err
	}
	profile, err := profileOf(file)
	if err != nil {
		return City{}, err
	}
	districts := make(map[string]string, len(file.Districts))
	for _, district := range file.Districts {
		if district.Slug == "" || district.Name == "" {
			return City{}, fmt.Errorf("city: district %q has no name", district.Slug)
		}
		districts[district.Slug] = district.Name
	}
	places := make([]city.Place, 0, len(file.Places))
	seen := make(map[string]bool, len(file.Places))
	for _, place := range file.Places {
		if place.Slug == "" || place.Name == "" {
			return City{}, fmt.Errorf("city: place %q has no name", place.Slug)
		}
		if place.Slug == profile.Slug {
			return City{}, fmt.Errorf("city: place %q takes the city slug", place.Slug)
		}
		if seen[place.Slug] {
			return City{}, fmt.Errorf("city: place %q is listed twice", place.Slug)
		}
		seen[place.Slug] = true
		if !kindAllowed[place.Kind] {
			return City{}, fmt.Errorf("city: place %q has unknown kind %q", place.Slug, place.Kind)
		}
		name, ok := districts[place.District]
		if place.District != "" && !ok {
			return City{}, fmt.Errorf("city: place %q has unknown district %q", place.Slug, place.District)
		}
		places = append(places, city.Place{
			ID: place.Slug, Name: place.Name, Kind: place.Kind,
			District: name, DistrictSlug: place.District,
		})
	}
	sources := make([]Source, 0, len(file.Sources))
	sourceSeen := make(map[string]bool, len(file.Sources))
	for _, source := range file.Sources {
		if source.Slug == "" || source.URL == "" {
			return City{}, fmt.Errorf("city: source %q has no url", source.Slug)
		}
		if sourceSeen[source.Slug] {
			return City{}, fmt.Errorf("city: source %q is listed twice", source.Slug)
		}
		sourceSeen[source.Slug] = true
		if source.Level != "city" && source.Level != "country" {
			return City{}, fmt.Errorf("city: source %q has level %q", source.Slug, source.Level)
		}
		if source.Language == "" {
			return City{}, fmt.Errorf("city: source %q has no language", source.Slug)
		}
		active := true
		if source.Active != nil {
			active = *source.Active
		}
		name := source.Name
		if name == "" {
			name = source.Slug
		}
		sources = append(sources, Source{
			ID:       source.Slug,
			Name:     name,
			Level:    source.Level,
			Language: source.Language,
			URL:      source.URL,
			Active:   active,
		})
	}
	return City{Profile: profile, Places: places, Sources: sources}, nil
}

func profileOf(file cityFile) (city.Profile, error) {
	if file.City.Slug == "" {
		return city.Profile{}, errors.New("city: slug is required")
	}
	if file.City.Name == "" {
		return city.Profile{}, errors.New("city: name is required")
	}
	if file.City.Country == "" {
		return city.Profile{}, errors.New("city: country is required")
	}
	if file.City.Timezone == "" {
		return city.Profile{}, errors.New("city: timezone is required")
	}
	if _, err := time.LoadLocation(file.City.Timezone); err != nil {
		return city.Profile{}, fmt.Errorf("city: timezone %q: %w", file.City.Timezone, err)
	}
	if file.City.Language == "" {
		return city.Profile{}, errors.New("city: language is required")
	}
	return city.Profile{
		Slug: file.City.Slug, Name: file.City.Name, Country: file.City.Country,
		Timezone: file.City.Timezone, Language: file.City.Language,
	}, nil
}
