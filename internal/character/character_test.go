// Проверки канона: обязательные поля, базовая линия настроения и привязка реплики к теме словарём.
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

func TestMoodBaselineIsWithinItsAxes(t *testing.T) {
	profile := sampleProfile()
	profile.Temperament.Baseline.Tension = 1.4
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
