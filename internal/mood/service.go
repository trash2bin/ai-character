// Сервис настроения: чтение для фронта, сброс человеком и ручная правка в приёмке.
package mood

import (
	"context"
	"fmt"
	"time"
)

// Store это то, что сервису нужно от хранилища.
type Store interface {
	MoodState(ctx context.Context, characterID string) (State, error)
	MoodJournal(ctx context.Context, characterID string, limit int) ([]Change, error)
	ChangeMood(ctx context.Context, characterID string, change Change, settings Settings) (State, Delta, bool, error)
}

// View это ответ фронту: метка, оси и журнал.
type View struct {
	Label   string   `json:"label"`
	Axes    Axes     `json:"axes"`
	Changes []Change `json:"changes"`
}

// Service привязан к одному персонажу: настроение у приложения одно.
type Service struct {
	Store       Store
	CharacterID string
	Settings    Settings
}

func (s *Service) View(ctx context.Context, limit int) (View, error) {
	state, err := s.Store.MoodState(ctx, s.CharacterID)
	if err != nil {
		return View{}, err
	}
	changes, err := s.Store.MoodJournal(ctx, s.CharacterID, limit)
	if err != nil {
		return View{}, err
	}
	return View{Label: Label(state.Axes), Axes: state.Axes, Changes: changes}, nil
}

// Reset возвращает базовую линию и оставляет запись в журнале.
func (s *Service) Reset(ctx context.Context, reason string) (State, error) {
	if reason == "" {
		reason = "сброс настроения"
	}
	state, _, _, err := s.Store.ChangeMood(ctx, s.CharacterID, Change{Source: SourceReset, Reason: reason}, s.Settings)
	return state, err
}

// Manual это путь приёмки: причина «приёмка» попадает в журнал как есть.
func (s *Service) Manual(ctx context.Context, delta Delta) (State, error) {
	if delta == (Delta{}) {
		return State{}, fmt.Errorf("%w: at least one axis must move", ErrEmptyReason)
	}
	state, _, _, err := s.Store.ChangeMood(ctx, s.CharacterID, Change{
		Source: SourceAdmin,
		Reason: "приёмка",
		Delta:  delta,
	}, s.Settings)
	return state, err
}

// ApplyEvent применяет влияние наступившего события ровно один раз.
func (s *Service) ApplyEvent(ctx context.Context, sourceRef, reason string, impact Delta) (State, bool, error) {
	state, _, changed, err := s.Store.ChangeMood(ctx, s.CharacterID, Change{
		Source:    SourceEvent,
		Reason:    reason,
		SourceRef: sourceRef,
		Delta:     impact,
		At:        time.Now().UTC(),
	}, s.Settings)
	return state, changed, err
}
