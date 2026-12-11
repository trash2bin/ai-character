// Проверки канона: обязательные поля, пределы темперамента и привязка реплики к теме словарём.
package character

import (
	"errors"
	"testing"
)

func TestProfileNeedsGreeting(t *testing.T) {
	profile := sampleProfile()
	profile.Greeting = " "
	if err := profile.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("validate = %v, want ErrInvalid", err)
	}
}

func TestTemperamentLimitsAreOrdered(t *testing.T) {
	profile := sampleProfile()
	profile.Temperament.Limits["warmth"] = Limit{Default: 0.9, Min: 0.2, Max: 0.5}
	if err := profile.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("validate = %v, want ErrInvalid", err)
	}
}

func TestFriendNeedsKnownKind(t *testing.T) {
	friend := Friend{Slug: "marina", Name: "Марина", Kind: "соседка", Warmth: 0.5}
	if err := friend.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("validate = %v, want ErrInvalid", err)
	}
}

func TestMatchTopicBySynonym(t *testing.T) {
	topics := []Topic{
		{Slug: "cinema", Label: "Кино", Synonyms: []string{"кино", "сеанс", "картина"}},
		{Slug: "books", Label: "Книги", Synonyms: []string{"книга", "библиотека"}},
	}
	topic, ok := MatchTopic(topics, "Ну и картина, я тебе скажу")
	if !ok || topic.Slug != "cinema" {
		t.Fatalf("match = %q, %t, want cinema", topic.Slug, ok)
	}
	if _, ok := MatchTopic(topics, "погода испортилась"); ok {
		t.Fatal("unknown word was matched to a topic")
	}
}
