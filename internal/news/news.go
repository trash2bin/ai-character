// Новости города и страны: типы, нормализация ссылки и запись в след диалога.
package news

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// разделяет городские и страновые источники: персонаж говорит про город чаще.
type Level string

const (
	LevelCity    Level = "city"
	LevelCountry Level = "country"
)

// отбрасывает новость без ссылки: проверяемость это свойство данных.
var ErrNoURL = errors.New("news without a link")

// источник новостей: адрес ленты и уровень, другого способа доступа нет.
type Source struct {
	ID       string
	Name     string
	Level    Level
	Language string
	URL      string
	Active   bool
}

// след последней попытки сбора по источнику.
type State struct {
	SourceID      string
	LastSuccessAt time.Time
	LastAttemptAt time.Time
	ETag          string
	LastModified  string
	LastError     string
}

// сохранённая новость: заголовок, краткое описание и ссылка, без полного текста.
type Item struct {
	ID           int64
	SourceID     string
	SourceName   string
	Title        string
	Summary      string
	URL          string
	CanonicalURL string
	Language     string
	Level        Level
	PublishedAt  time.Time
}

// новость, попавшая к модели, вместе с причиной: человек видит, откуда она взялась.
type Selected struct {
	Item
	Why string
}

// причины записи в след: путь, которым новость дошла до модели.
const (
	WhyReadNews = "прочитал: read_news"
	WhyReadOne  = "прочитал: read_news_item"
)

// вырезаются при нормализации: без них одна новость не двоится.
var trackingParams = []string{
	"utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content",
	"utm_referrer", "gclid", "fbclid", "yclid", "from", "ref",
}

// приводит ссылку к виду, по которому работает дедупликация.
func CanonicalURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ErrNoURL
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoURL, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("%w: scheme %q", ErrNoURL, parsed.Scheme)
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("%w: no host", ErrNoURL)
	}
	parsed.Fragment = ""
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Scheme = "https"
	query := parsed.Query()
	for _, name := range trackingParams {
		query.Del(name)
	}
	parsed.RawQuery = query.Encode()
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return parsed.String(), nil
}

// Used это новость, побывавшая у модели: её показывает фронт со ссылкой.
type Used struct {
	ID          int64
	Title       string
	Summary     string
	URL         string
	SourceID    string
	SourceName  string
	Level       Level
	PublishedAt time.Time
	SelectedAt  time.Time
	Why         string
}
