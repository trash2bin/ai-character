// Новости города и страны: типы, нормализация ссылки и отбор по релевантности.
package news

import (
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Level разделяет городские и страновые источники: персонаж говорит про город чаще.
type Level string

const (
	LevelCity    Level = "city"
	LevelCountry Level = "country"
)

// Kind это способ доступа к источнику; API и ручной ввод пока не собираются.
type Kind string

const (
	KindRSS    Kind = "rss"
	KindAPI    Kind = "api"
	KindManual Kind = "manual"
)

// ErrNoURL отбрасывает новость без ссылки: проверяемость это свойство данных.
var ErrNoURL = errors.New("news without a link")

// Source это источник из профиля города.
type Source struct {
	ID       string
	Name     string
	Level    Level
	Kind     Kind
	Language string
	URL      string
	Active   bool
}

// State это след последней попытки сбора по источнику.
type State struct {
	SourceID      string
	LastSuccessAt time.Time
	LastAttemptAt time.Time
	ETag          string
	LastModified  string
	LastError     string
}

// Item это сохранённая новость: заголовок, краткое описание и ссылка, без полного текста.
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
	Places       []string
	Topics       []string
}

// Selected это новость, попавшая в контекст, вместе с объяснением отбора.
type Selected struct {
	Item
	Score float64
	Why   string
}

// trackingParams вырезаются при нормализации: без них одна новость не двоится.
var trackingParams = []string{
	"utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content",
	"utm_referrer", "gclid", "fbclid", "yclid", "from", "ref",
}

// CanonicalURL приводит ссылку к виду, по которому работает дедупликация.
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

// Vocabulary это слова, по которым новость узнаётся как близкая персонажу.
type Vocabulary struct {
	Places map[string][]string
	Topics map[string][]string
}

// Select отбирает новости в контекст: совпадение по месту весит больше темы, свежесть множит.
func Select(items []Item, vocabulary Vocabulary, now time.Time, limit int) []Selected {
	if limit <= 0 {
		return nil
	}
	selected := make([]Selected, 0, len(items))
	for _, item := range items {
		canonical := item.CanonicalURL
		if canonical == "" {
			if _, err := CanonicalURL(item.URL); err != nil {
				continue
			}
		}
		score, why := scoreOf(item, vocabulary, now)
		// новость без совпадения по месту или теме не попадает в контекст
		if score == 0 {
			continue
		}
		selected = append(selected, Selected{Item: item, Score: score, Why: why})
	}
	sort.SliceStable(selected, func(i, j int) bool {
		if selected[i].Score != selected[j].Score {
			return selected[i].Score > selected[j].Score
		}
		return selected[i].PublishedAt.After(selected[j].PublishedAt)
	})
	if len(selected) > limit {
		selected = selected[:limit]
	}
	return selected
}

// scoreOf возвращает вес и короткое объяснение, почему новость попала в контекст.
func scoreOf(item Item, vocabulary Vocabulary, now time.Time) (float64, string) {
	// совпадения, найденные при сборе, важнее пересчёта: они объясняют запись
	placeHits := item.Places
	if len(placeHits) == 0 {
		placeHits = matches(item.Title, vocabulary.Places)
	}
	topicHits := item.Topics
	if len(topicHits) == 0 {
		topicHits = matches(item.Title, vocabulary.Topics)
	}
	score := float64(len(placeHits))*3 + float64(len(topicHits))*2
	if score == 0 {
		return 0, ""
	}
	freshness := 1.0
	if age := now.Sub(item.PublishedAt); age > 0 {
		freshness = 1 / (1 + age.Hours()/24)
	}
	reasons := make([]string, 0, 2)
	if len(placeHits) > 0 {
		reasons = append(reasons, "место: "+strings.Join(placeHits, ", "))
	}
	if len(topicHits) > 0 {
		reasons = append(reasons, "тема: "+strings.Join(topicHits, ", "))
	}
	return score * freshness, strings.Join(reasons, "; ")
}

// matches ищет словарь по основам слов: новости пишут «на Невском», а словарь знает «Невский».
func matches(haystack string, vocabulary map[string][]string) []string {
	words := stems(haystack)
	found := make([]string, 0, 2)
	for slug, entries := range vocabulary {
		if hits(words, entries) {
			found = append(found, slug)
		}
	}
	sort.Strings(found)
	return found
}

// hits отвечает, встретилось ли в тексте хоть одно слово словаря.
func hits(words map[string]struct{}, entries []string) bool {
	for _, entry := range entries {
		for word := range stems(entry) {
			if _, ok := words[word]; ok {
				return true
			}
		}
	}
	return false
}

// stems режет текст на основы слов: совпадение по целому слову, а не по куску строки.
func stems(text string) map[string]struct{} {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	found := make(map[string]struct{}, len(words))
	for _, word := range words {
		// короткие слова слишком общие: «дом» нашёлся бы в половине новостей
		if len([]rune(word)) < minStem {
			continue
		}
		found[stem(word)] = struct{}{}
	}
	return found
}

// endings снимаются со слова: падежи и роды одного слова дают одну основу.
var endings = []string{
	"ами", "ями", "ого", "его", "ому", "ему", "ыми", "ими", "ов", "ев", "ах", "ях",
	"ой", "ей", "ом", "ем", "ый", "ий", "ая", "ое", "ые", "ие", "ую", "юю",
	"а", "я", "ы", "и", "е", "у", "ю", "о",
}

// stem снимает окончание: «Невском» и «Невский» дают одну основу, а «Каменке» и «Каменноостровский» нет.
func stem(word string) string {
	runes := []rune(strings.ToLower(strings.TrimSpace(word)))
	for _, ending := range endings {
		suffix := []rune(ending)
		if len(runes) <= len(suffix)+3 {
			continue
		}
		if string(runes[len(runes)-len(suffix):]) == ending {
			return string(runes[:len(runes)-len(suffix)])
		}
	}
	return string(runes)
}

// minStem отсекает слова, по которым совпадение ничего не значит.
const minStem = 4

// genericWords это прилагательные и служебные слова адресов: по ним узнаётся не место, а всё подряд.
var genericWords = map[string]struct{}{
	"большой": {}, "малый": {}, "новый": {}, "старый": {}, "средний": {}, "верхний": {},
	"нижний": {}, "северный": {}, "южный": {}, "западный": {}, "восточный": {},
	"проспект": {}, "улица": {}, "набережная": {}, "площадь": {}, "переулок": {}, "проезд": {},
	"дом": {}, "на": {}, "в": {}, "и": {}, "рынок": {}, "сад": {}, "парк": {},
	"имени": {}, "памятник": {}, "летия": {}, "год": {}, "года": {}, "города": {},
	"кафе": {}, "магазин": {}, "книжный": {}, "булочная": {}, "кинотеатр": {}, "киностудия": {},
	"летний": {}, "зимний": {}, "весенний": {}, "осенний": {},
}

// genericStems это основы служебных слов: сравнение идёт по ним, а не по падежу.
var genericStems = func() map[string]struct{} {
	stems := make(map[string]struct{}, len(genericWords))
	for word := range genericWords {
		stems[stem(word)] = struct{}{}
	}
	return stems
}()

// PlaceWords отбирает из названия места слова, по которым оно узнаётся в тексте новости.
func PlaceWords(name string) []string {
	words := make([]string, 0, 4)
	for _, word := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len([]rune(word)) < minStem {
			continue
		}
		if _, generic := genericStems[stem(word)]; generic {
			continue
		}
		words = append(words, word)
	}
	return words
}

// Tags проставляет совпадения по месту и теме на момент сбора.
// Сигналом служит заголовок: в описании те же слова значат другое («18-летнего» и «Летний сад»).
func Tags(title string, vocabulary Vocabulary) (places, topics []string) {
	return matches(title, vocabulary.Places), matches(title, vocabulary.Topics)
}

// Place это место города: по его названию новость узнаётся как местная.
type Place struct {
	ID       string
	Name     string
	Kind     string
	District string
}

// Used это новость, побывавшая в контексте диалога: её показывает фронт со ссылкой.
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
