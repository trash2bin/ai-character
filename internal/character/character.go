// Устойчивые черты персонажа: профиль, друзья, словарь тем и темперамент.
// Сборка контекста из этих данных живёт в prompt.go, чтение канона — в composer.go.
package character

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

var (
	// канона нет: сид не загружен.
	ErrNotFound = errors.New("character not found")

	// данные канона не годятся для сборки контекста.
	ErrInvalid = errors.New("character is not valid")
)

// тип связи: перечисление, по нему фильтруются друзья в событиях.
type Kind string

const (
	KindColleague Kind = "colleague"
	KindFriend    Kind = "friend"
	KindNeighbour Kind = "neighbour"
	KindFamily    Kind = "family"
	KindMentor    Kind = "mentor"
)

var kinds = map[Kind]bool{
	KindColleague: true,
	KindFriend:    true,
	KindNeighbour: true,
	KindFamily:    true,
	KindMentor:    true,
}

// три оси настроения и базовая линия из темперамента.
type Mood struct {
	Valence float64 `json:"valence"`
	Energy  float64 `json:"energy"`
	Tension float64 `json:"tension"`
}

// пределы параметра общения: адаптация двигает значение внутри них.
type Limit struct {
	Default float64 `json:"default"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
}

// черты характера, из которых читают настроение и адаптация.
type Temperament struct {
	Baseline Mood             `json:"mood_baseline"`
	Label    string           `json:"label"`
	Limits   map[string]Limit `json:"adaptation_defaults"`
}

// параметры общения, которые двигает адаптация.
var LimitNames = []string{"briefness", "warmth", "humor", "initiative"}

type Profile struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Age          int         `json:"age"`
	Origin       string      `json:"origin"`
	Job          string      `json:"job"`
	Biography    string      `json:"biography"`
	Greeting     string      `json:"greeting"`
	Habits       []string    `json:"habits"`
	Interests    []string    `json:"interests"`
	SpeechQuirks []string    `json:"speech_quirks"`
	Temperament  Temperament `json:"temperament"`
}

type Friend struct {
	Slug     string  `json:"slug"`
	Name     string  `json:"name"`
	Age      int     `json:"age"`
	Kind     Kind    `json:"kind"`
	Role     string  `json:"role"`
	Relation string  `json:"relation"`
	Warmth   float64 `json:"warmth"`
	Met      string  `json:"met"`
	Archived bool    `json:"archived"`
}

type Topic struct {
	Slug     string   `json:"slug"`
	Label    string   `json:"label"`
	Synonyms []string `json:"synonyms"`
}

// правило поведения: текст правит приёмка, порядок задаётся позицией.
type Rule struct {
	Slug     string `json:"slug"`
	Text     string `json:"text"`
	Enabled  bool   `json:"enabled"`
	Position int    `json:"position"`
}

// снимок канона: им объясняется, по каким данным шёл старый ответ.
type Snapshot struct {
	Profile Profile  `json:"profile"`
	Friends []Friend `json:"friends"`
	Topics  []Topic  `json:"topics"`
	Rules   []Rule   `json:"rules"`
}

// правила идут в промпт в объявленном порядке и без отключённых.
func (s Snapshot) EnabledRules() []string {
	rules := make([]string, 0, len(s.Rules))
	for _, rule := range s.Rules {
		if rule.Enabled && strings.TrimSpace(rule.Text) != "" {
			rules = append(rules, strings.TrimSpace(rule.Text))
		}
	}
	return rules
}

func (p Profile) Validate() error {
	switch {
	case strings.TrimSpace(p.ID) == "":
		return fmt.Errorf("%w: id is required", ErrInvalid)
	case strings.TrimSpace(p.Name) == "":
		return fmt.Errorf("%w: name is required", ErrInvalid)
	case p.Age <= 0:
		return fmt.Errorf("%w: age must be positive", ErrInvalid)
	case strings.TrimSpace(p.Greeting) == "":
		return fmt.Errorf("%w: greeting is required", ErrInvalid)
	}
	return p.Temperament.Validate()
}

func (t Temperament) Validate() error {
	for _, axis := range []struct {
		name  string
		value float64
	}{{"valence", t.Baseline.Valence}, {"energy", t.Baseline.Energy}, {"tension", t.Baseline.Tension}} {
		if axis.value < 0 || axis.value > 1 {
			return fmt.Errorf("%w: mood baseline %s must be between 0 and 1", ErrInvalid, axis.name)
		}
	}
	for _, name := range LimitNames {
		limit, ok := t.Limits[name]
		if !ok {
			return fmt.Errorf("%w: limit %s is required", ErrInvalid, name)
		}
		if limit.Min < 0 || limit.Min > limit.Default || limit.Default > limit.Max || limit.Max > 1 {
			return fmt.Errorf("%w: limit %s must satisfy 0 <= min <= default <= max <= 1", ErrInvalid, name)
		}
	}
	return nil
}

func (f Friend) Validate() error {
	switch {
	case strings.TrimSpace(f.Slug) == "":
		return fmt.Errorf("%w: friend slug is required", ErrInvalid)
	case strings.TrimSpace(f.Name) == "":
		return fmt.Errorf("%w: friend name is required", ErrInvalid)
	case !kinds[f.Kind]:
		return fmt.Errorf("%w: friend %s has unknown kind %q", ErrInvalid, f.Slug, f.Kind)
	case f.Warmth < 0 || f.Warmth > 1:
		return fmt.Errorf("%w: friend %s warmth must be between 0 and 1", ErrInvalid, f.Slug)
	}
	return nil
}

func (s Snapshot) Validate() error {
	if err := s.Profile.Validate(); err != nil {
		return err
	}
	for _, friend := range s.Friends {
		if err := friend.Validate(); err != nil {
			return err
		}
	}
	for _, topic := range s.Topics {
		if strings.TrimSpace(topic.Slug) == "" || strings.TrimSpace(topic.Label) == "" {
			return fmt.Errorf("%w: topic slug and label are required", ErrInvalid)
		}
	}
	seen := make(map[string]bool, len(s.Rules))
	for _, rule := range s.Rules {
		if strings.TrimSpace(rule.Slug) == "" || strings.TrimSpace(rule.Text) == "" {
			return fmt.Errorf("%w: rule slug and text are required", ErrInvalid)
		}
		if seen[rule.Slug] {
			return fmt.Errorf("%w: rule %s is declared twice", ErrInvalid, rule.Slug)
		}
		seen[rule.Slug] = true
	}
	return nil
}

// ищет тему по формам слова, а не по догадке модели: словарь живёт в каноне.
func MatchTopic(topics []Topic, text string) (Topic, bool) {
	words := make(map[string]bool)
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) }) {
		words[word] = true
	}
	for _, topic := range topics {
		for _, synonym := range topic.Synonyms {
			if words[strings.ToLower(synonym)] {
				return topic, true
			}
		}
	}
	return Topic{}, false
}
