// Разбор черновика жизни: арки и события из docs/seed/life.yaml.
package seed

import (
	"github.com/trash2bin/ai-character/internal/life"
)

type lifeFile struct {
	Arcs   []arcSpec   `yaml:"arcs"`
	Events []eventSpec `yaml:"events"`
}

type arcSpec struct {
	Slug    string `yaml:"slug"`
	Title   string `yaml:"title"`
	Summary string `yaml:"summary"`
	Active  *bool  `yaml:"active"`
}

type eventSpec struct {
	Slug          string   `yaml:"slug"`
	Arc           string   `yaml:"arc"`
	Type          string   `yaml:"type"`
	Text          string   `yaml:"text"`
	Place         string   `yaml:"place"`
	NewsTopic     string   `yaml:"news_topic"`
	Friends       []string `yaml:"friends"`
	MoodImpact    impact   `yaml:"mood_impact"`
	TellUser      bool     `yaml:"tell_user"`
	ChancePerHour float64  `yaml:"chance_per_hour"`
	MinGapHours   int      `yaml:"min_gap_hours"`
	Active        *bool    `yaml:"active"`
}

type impact struct {
	Valence float64 `yaml:"valence"`
	Energy  float64 `yaml:"energy"`
	Tension float64 `yaml:"tension"`
}

func LoadLife(path string) (life.Snapshot, error) {
	var file lifeFile
	if err := decode(path, &file); err != nil {
		return life.Snapshot{}, err
	}
	snapshot := life.Snapshot{
		Arcs:   make([]life.Arc, 0, len(file.Arcs)),
		Events: make([]life.Event, 0, len(file.Events)),
	}
	for _, arc := range file.Arcs {
		snapshot.Arcs = append(snapshot.Arcs, life.Arc{
			ID:      arc.Slug,
			Title:   arc.Title,
			Summary: arc.Summary,
			Active:  enabled(arc.Active),
		})
	}
	for _, event := range file.Events {
		snapshot.Events = append(snapshot.Events, life.Event{
			ID:            event.Slug,
			ArcID:         event.Arc,
			Kind:          life.Kind(event.Type),
			Text:          event.Text,
			PlaceSlug:     event.Place,
			NewsTopic:     event.NewsTopic,
			Friends:       event.Friends,
			Impact:        life.Impact{Valence: event.MoodImpact.Valence, Energy: event.MoodImpact.Energy, Tension: event.MoodImpact.Tension},
			TellUser:      event.TellUser,
			ChancePerHour: event.ChancePerHour,
			MinGapHours:   event.MinGapHours,
			Active:        enabled(event.Active),
		})
	}
	if err := snapshot.Validate(); err != nil {
		return life.Snapshot{}, err
	}
	return snapshot, nil
}

// отсутствие поля значит «включено»: черновик не обязан повторять значение по умолчанию
func enabled(value *bool) bool {
	return value == nil || *value
}
