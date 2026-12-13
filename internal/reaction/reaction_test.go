package reaction

import "testing"

func TestParseAcceptsKnownReactionsOnly(t *testing.T) {
	for _, value := range []string{"love", "laugh", "fire", "confused"} {
		if _, ok := Parse(value); !ok {
			t.Fatalf("reaction %q is rejected", value)
		}
	}
	for _, value := range []string{"", "like", "LOVE", "fire "} {
		if _, ok := Parse(value); ok {
			t.Fatalf("reaction %q is accepted", value)
		}
	}
}

func TestEveryReactionHasItsOwnEmoji(t *testing.T) {
	seen := make(map[string]Reaction, len(All))
	for _, value := range All {
		emoji := value.Emoji()
		if emoji == "" {
			t.Fatalf("reaction %q has no emoji", value)
		}
		if other, taken := seen[emoji]; taken {
			t.Fatalf("reactions %q and %q share emoji %q", other, value, emoji)
		}
		seen[emoji] = value
	}
}
