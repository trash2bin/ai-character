// Загрузка канона из черновиков docs/seed: YAML разбирается в снимок профиля.
package seed

import (
	"bytes"
	"fmt"
	"os"

	"go.yaml.in/yaml/v4"

	"github.com/trash2bin/ai-character/internal/character"
)

type characterFile struct {
	Character characterSpec `yaml:"character"`
	Friends   []friendSpec  `yaml:"friends"`
	Rules     []ruleSpec    `yaml:"rules"`
}

type characterSpec struct {
	Slug         string      `yaml:"slug"`
	Name         string      `yaml:"name"`
	Age          int         `yaml:"age"`
	Origin       string      `yaml:"origin"`
	Job          string      `yaml:"job"`
	Biography    string      `yaml:"biography"`
	Habits       []string    `yaml:"habits"`
	Interests    []string    `yaml:"interests"`
	SpeechQuirks []string    `yaml:"speech_quirks"`
	Greeting     string      `yaml:"greeting"`
	Temperament  temperament `yaml:"temperament"`
}

type temperament struct {
	Baseline character.Mood `yaml:"mood_baseline"`
	Label    string         `yaml:"label"`
}

type friendSpec struct {
	Slug     string  `yaml:"slug"`
	Name     string  `yaml:"name"`
	Age      int     `yaml:"age"`
	Kind     string  `yaml:"kind"`
	Role     string  `yaml:"role"`
	Relation string  `yaml:"relation"`
	Warmth   float64 `yaml:"warmth"`
	Met      string  `yaml:"met"`
}

type ruleSpec struct {
	Slug    string `yaml:"slug"`
	Text    string `yaml:"text"`
	Enabled *bool  `yaml:"enabled"`
}

type topicsFile struct {
	Topics []topicSpec `yaml:"topics"`
}

type topicSpec struct {
	Slug     string   `yaml:"slug"`
	Label    string   `yaml:"label"`
	Synonyms []string `yaml:"synonyms"`
}

// читает профиль и словарь тем: весов у тем нет, важность решает модель по разговору.
func LoadCharacter(characterPath, topicsPath string) (character.Snapshot, error) {
	var file characterFile
	if err := decode(characterPath, &file); err != nil {
		return character.Snapshot{}, err
	}
	var topics topicsFile
	if err := decode(topicsPath, &topics); err != nil {
		return character.Snapshot{}, err
	}
	snapshot := character.Snapshot{
		Profile: character.Profile{
			ID:           file.Character.Slug,
			Name:         file.Character.Name,
			Age:          file.Character.Age,
			Origin:       file.Character.Origin,
			Job:          file.Character.Job,
			Biography:    file.Character.Biography,
			Greeting:     file.Character.Greeting,
			Habits:       file.Character.Habits,
			Interests:    file.Character.Interests,
			SpeechQuirks: file.Character.SpeechQuirks,
			Temperament: character.Temperament{
				Baseline: file.Character.Temperament.Baseline,
				Label:    file.Character.Temperament.Label,
			},
		},
		Friends: make([]character.Friend, 0, len(file.Friends)),
		Topics:  make([]character.Topic, 0, len(topics.Topics)),
		Rules:   make([]character.Rule, 0, len(file.Rules)),
	}
	for _, friend := range file.Friends {
		snapshot.Friends = append(snapshot.Friends, character.Friend{
			Slug:     friend.Slug,
			Name:     friend.Name,
			Age:      friend.Age,
			Kind:     character.Kind(friend.Kind),
			Role:     friend.Role,
			Relation: friend.Relation,
			Warmth:   friend.Warmth,
			Met:      friend.Met,
		})
	}
	for index, rule := range file.Rules {
		enabled := true
		if rule.Enabled != nil {
			enabled = *rule.Enabled
		}
		snapshot.Rules = append(snapshot.Rules, character.Rule{
			Slug: rule.Slug, Text: rule.Text, Enabled: enabled, Position: index + 1,
		})
	}
	for _, topic := range topics.Topics {
		snapshot.Topics = append(snapshot.Topics, character.Topic{
			Slug:     topic.Slug,
			Label:    topic.Label,
			Synonyms: topic.Synonyms,
		})
	}
	if err := snapshot.Validate(); err != nil {
		return character.Snapshot{}, err
	}
	return snapshot, nil
}

func decode(path string, into any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read seed %s: %w", path, err)
	}
	// опечатка в ключе иначе проходит молча: сид грузится без части данных
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(into); err != nil {
		return fmt.Errorf("decode seed %s: %w", path, err)
	}
	return nil
}
