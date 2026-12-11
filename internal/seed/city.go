// Разбор черновика города: места и источники новостей из docs/seed/city.yaml.
package seed

import (
	"errors"
	"fmt"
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
		Kind     string `yaml:"kind"`
		Language string `yaml:"language"`
		URL      string `yaml:"url"`
		Active   *bool  `yaml:"active"`
	} `yaml:"news_sources"`
}

// Place это место города в том виде, в каком оно грузится в базу.
type Place struct {
	ID       string
	Name     string
	Kind     string
	District string
}

// Source это источник новостей из профиля города.
type Source struct {
	ID       string
	Name     string
	Level    string
	Kind     string
	Language string
	URL      string
	Active   bool
}

// LoadCity читает город, места и источники: без города новости не отбираются.
func LoadCity(path string) ([]Place, []Source, error) {
	var file cityFile
	if err := decode(path, &file); err != nil {
		return nil, nil, err
	}
	if file.City.Slug == "" {
		return nil, nil, errors.New("city: slug is required")
	}
	// сам город тоже место: местные новости узнаются по его названию
	places := make([]Place, 0, len(file.Places)+1)
	places = append(places, Place{ID: file.City.Slug, Name: file.City.Name, Kind: "city"})
	for _, place := range file.Places {
		if place.Slug == "" || place.Name == "" {
			return nil, nil, fmt.Errorf("city: place %q has no name", place.Slug)
		}
		places = append(places, Place{ID: place.Slug, Name: place.Name, Kind: place.Kind, District: place.District})
	}
	sources := make([]Source, 0, len(file.Sources))
	for _, source := range file.Sources {
		if source.Slug == "" || source.URL == "" {
			return nil, nil, fmt.Errorf("city: source %q has no url", source.Slug)
		}
		if source.Level != "city" && source.Level != "country" {
			return nil, nil, fmt.Errorf("city: source %q has level %q", source.Slug, source.Level)
		}
		if source.Kind != "rss" && source.Kind != "api" && source.Kind != "manual" {
			return nil, nil, fmt.Errorf("city: source %q has kind %q", source.Slug, source.Kind)
		}
		if source.Language == "" {
			return nil, nil, fmt.Errorf("city: source %q has no language", source.Slug)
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
			Kind:     source.Kind,
			Language: source.Language,
			URL:      source.URL,
			Active:   active,
		})
	}
	return places, sources, nil
}
