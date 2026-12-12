// Канон персонажа в Postgres: профиль, друзья, словарь тем, версии и привязка версии к сессии.
package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/jackc/pgx/v5"

	"github.com/trash2bin/ai-character/internal/character"
	"github.com/trash2bin/ai-character/internal/db/sqlcdb"
)

func (s *Store) Character(ctx context.Context, id string) (character.Profile, error) {
	row, err := s.q.LoadCharacter(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return character.Profile{}, character.ErrNotFound
		}
		return character.Profile{}, fmt.Errorf("load character: %w", err)
	}
	profile := character.Profile{
		ID:        row.ID,
		Name:      row.Name,
		Age:       int(row.Age),
		Origin:    row.Origin,
		Job:       row.Job,
		Biography: row.Biography,
		Greeting:  row.Greeting,
	}
	for _, field := range []struct {
		raw  []byte
		into *[]string
	}{
		{row.Habits, &profile.Habits},
		{row.Interests, &profile.Interests},
		{row.SpeechQuirks, &profile.SpeechQuirks},
	} {
		if err := json.Unmarshal(field.raw, field.into); err != nil {
			return character.Profile{}, fmt.Errorf("decode character field: %w", err)
		}
	}
	if err := json.Unmarshal(row.Temperament, &profile.Temperament); err != nil {
		return character.Profile{}, fmt.Errorf("decode temperament: %w", err)
	}
	return profile, nil
}

func (s *Store) Friends(ctx context.Context, characterID string) ([]character.Friend, error) {
	rows, err := s.q.ListFriends(ctx, characterID)
	if err != nil {
		return nil, fmt.Errorf("list friends: %w", err)
	}
	friends := make([]character.Friend, 0, len(rows))
	for _, row := range rows {
		friends = append(friends, character.Friend{
			Slug:     row.Slug,
			Name:     row.Name,
			Age:      int(row.Age),
			Kind:     character.Kind(row.Kind),
			Role:     row.Role,
			Relation: row.Relation,
			Warmth:   row.Warmth,
			Met:      row.Met,
			Archived: row.Archived,
		})
	}
	return friends, nil
}

// правила для промпта: только включённые и в объявленном порядке.
func (s *Store) Rules(ctx context.Context, characterID string) ([]character.Rule, error) {
	rows, err := s.q.ListRules(ctx, characterID)
	if err != nil {
		return nil, fmt.Errorf("list rules: %w", err)
	}
	rules := make([]character.Rule, 0, len(rows))
	for _, row := range rows {
		rules = append(rules, character.Rule{
			Slug: row.Slug, Text: row.Text, Enabled: row.Enabled, Position: int(row.Position),
		})
	}
	return rules, nil
}

// правила для приёмки: отключённые тоже видны, иначе их нечем включить обратно.
func (s *Store) AllRules(ctx context.Context, characterID string) ([]character.Rule, error) {
	rows, err := s.q.ListAllRules(ctx, characterID)
	if err != nil {
		return nil, fmt.Errorf("list all rules: %w", err)
	}
	rules := make([]character.Rule, 0, len(rows))
	for _, row := range rows {
		rules = append(rules, character.Rule{
			Slug: row.Slug, Text: row.Text, Enabled: row.Enabled, Position: int(row.Position),
		})
	}
	return rules, nil
}

func (s *Store) Topics(ctx context.Context, characterID string) ([]character.Topic, error) {
	rows, err := s.q.ListTopics(ctx, characterID)
	if err != nil {
		return nil, fmt.Errorf("list topics: %w", err)
	}
	topics := make([]character.Topic, 0, len(rows))
	for _, row := range rows {
		var synonyms []string
		if err := json.Unmarshal(row.Synonyms, &synonyms); err != nil {
			return nil, fmt.Errorf("decode topic synonyms: %w", err)
		}
		topics = append(topics, character.Topic{Slug: row.Slug, Label: row.Label, Synonyms: synonyms})
	}
	return topics, nil
}

func (s *Store) CurrentVersion(ctx context.Context, characterID string) (int, error) {
	version, err := s.q.CurrentVersion(ctx, characterID)
	if err != nil {
		return 0, fmt.Errorf("read character version: %w", err)
	}
	return int(version), nil
}

// записывает канон и заводит новую версию, только если снимок изменился.
func (s *Store) SaveCharacter(ctx context.Context, snapshot character.Snapshot) (int, bool, error) {
	if err := snapshot.Validate(); err != nil {
		return 0, false, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, false, fmt.Errorf("begin character seed: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlcdb.New(tx)

	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return 0, false, fmt.Errorf("encode character snapshot: %w", err)
	}
	if err := saveCharacterRows(ctx, q, snapshot); err != nil {
		return 0, false, err
	}
	// базовая линия настроения задаётся темпераментом; текущее состояние сид не сбрасывает
	baseline := snapshot.Profile.Temperament.Baseline
	if err := q.UpsertMoodBaseline(ctx, sqlcdb.UpsertMoodBaselineParams{
		CharacterID: snapshot.Profile.ID,
		Valence:     baseline.Valence,
		Energy:      baseline.Energy,
		Tension:     baseline.Tension,
	}); err != nil {
		return 0, false, fmt.Errorf("save mood baseline: %w", err)
	}
	current, err := q.CurrentVersion(ctx, snapshot.Profile.ID)
	if err != nil {
		return 0, false, fmt.Errorf("read character version: %w", err)
	}
	changed := true
	if current > 0 {
		raw, err := q.LoadVersion(ctx, sqlcdb.LoadVersionParams{CharacterID: snapshot.Profile.ID, Version: current})
		if err != nil {
			return 0, false, fmt.Errorf("load character version: %w", err)
		}
		// jsonb не сохраняет порядок ключей, поэтому сравниваются значения, а не байты
		var stored character.Snapshot
		if err := json.Unmarshal(raw, &stored); err != nil {
			return 0, false, fmt.Errorf("decode character version: %w", err)
		}
		changed = !reflect.DeepEqual(stored, snapshot)
	}
	version := current
	if changed {
		version = current + 1
		if err := q.InsertVersion(ctx, sqlcdb.InsertVersionParams{
			CharacterID: snapshot.Profile.ID,
			Version:     version,
			Snapshot:    encoded,
		}); err != nil {
			return 0, false, fmt.Errorf("write character version: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, false, fmt.Errorf("commit character seed: %w", err)
	}
	if changed {
		s.loreChanged()
	}
	return int(version), changed, nil
}

func (s *Store) LoadSnapshot(ctx context.Context, characterID string, version int) (character.Snapshot, error) {
	raw, err := s.q.LoadVersion(ctx, sqlcdb.LoadVersionParams{CharacterID: characterID, Version: int32(version)})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return character.Snapshot{}, character.ErrNotFound
		}
		return character.Snapshot{}, fmt.Errorf("load character version: %w", err)
	}
	var snapshot character.Snapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return character.Snapshot{}, fmt.Errorf("decode character version: %w", err)
	}
	return snapshot, nil
}

// архивирование вместо удаления: записи о друге остаются в прошлых упоминаниях.
func (s *Store) ArchiveFriend(ctx context.Context, characterID, slug string) error {
	updated, err := s.q.ArchiveFriend(ctx, sqlcdb.ArchiveFriendParams{CharacterID: characterID, Slug: slug})
	if err != nil {
		return fmt.Errorf("archive friend: %w", err)
	}
	if updated == 0 {
		return character.ErrNotFound
	}
	// архивный друг уходит из лора: его текст не должен остаться в поиске
	s.loreChanged()
	return nil
}

func (s *Store) SaveSessionProfile(ctx context.Context, sessionID, characterID string, version int) error {
	if err := s.q.SaveSessionProfile(ctx, sqlcdb.SaveSessionProfileParams{
		SessionID:   sessionID,
		CharacterID: characterID,
		Version:     int32(version),
	}); err != nil {
		return fmt.Errorf("save session profile: %w", err)
	}
	return nil
}

func (s *Store) SessionProfileVersion(ctx context.Context, sessionID string) (int, error) {
	version, err := s.q.SessionProfileVersion(ctx, sessionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, character.ErrNotFound
		}
		return 0, fmt.Errorf("read session profile: %w", err)
	}
	return int(version), nil
}

func saveCharacterRows(ctx context.Context, q *sqlcdb.Queries, snapshot character.Snapshot) error {
	profile := snapshot.Profile
	habits, err := json.Marshal(profile.Habits)
	if err != nil {
		return fmt.Errorf("encode habits: %w", err)
	}
	interests, err := json.Marshal(profile.Interests)
	if err != nil {
		return fmt.Errorf("encode interests: %w", err)
	}
	quirks, err := json.Marshal(profile.SpeechQuirks)
	if err != nil {
		return fmt.Errorf("encode speech quirks: %w", err)
	}
	temperament, err := json.Marshal(profile.Temperament)
	if err != nil {
		return fmt.Errorf("encode temperament: %w", err)
	}
	if err := q.UpsertCharacter(ctx, sqlcdb.UpsertCharacterParams{
		ID:           profile.ID,
		Name:         profile.Name,
		Age:          int32(profile.Age),
		Origin:       profile.Origin,
		Job:          profile.Job,
		Biography:    profile.Biography,
		Habits:       habits,
		Interests:    interests,
		SpeechQuirks: quirks,
		Greeting:     profile.Greeting,
		Temperament:  temperament,
	}); err != nil {
		return fmt.Errorf("save character: %w", err)
	}
	for _, friend := range snapshot.Friends {
		if err := q.UpsertFriend(ctx, sqlcdb.UpsertFriendParams{
			CharacterID: profile.ID,
			Slug:        friend.Slug,
			Name:        friend.Name,
			Age:         int32(friend.Age),
			Kind:        sqlcdb.FriendKind(friend.Kind),
			Role:        friend.Role,
			Relation:    friend.Relation,
			Warmth:      friend.Warmth,
			Met:         friend.Met,
		}); err != nil {
			return fmt.Errorf("save friend %s: %w", friend.Slug, err)
		}
	}
	slugs := make([]string, 0, len(snapshot.Rules))
	for _, rule := range snapshot.Rules {
		slugs = append(slugs, rule.Slug)
		if err := q.UpsertRule(ctx, sqlcdb.UpsertRuleParams{
			CharacterID: profile.ID,
			Slug:        rule.Slug,
			Text:        rule.Text,
			Enabled:     rule.Enabled,
			Position:    int32(rule.Position),
		}); err != nil {
			return fmt.Errorf("save rule %s: %w", rule.Slug, err)
		}
	}
	// правило, которого больше нет в каноне, уходит из таблицы: история остаётся в версии.
	// nil значит, что версия записана до появления правил, и стирать их нельзя
	if snapshot.Rules != nil {
		if err := q.DeleteRulesNotIn(ctx, sqlcdb.DeleteRulesNotInParams{
			CharacterID: profile.ID,
			Slugs:       slugs,
		}); err != nil {
			return fmt.Errorf("drop stale rules: %w", err)
		}
	}
	for _, topic := range snapshot.Topics {
		synonyms, err := json.Marshal(topic.Synonyms)
		if err != nil {
			return fmt.Errorf("encode topic synonyms: %w", err)
		}
		if err := q.UpsertTopic(ctx, sqlcdb.UpsertTopicParams{
			CharacterID: profile.ID,
			Slug:        topic.Slug,
			Label:       topic.Label,
			Synonyms:    synonyms,
		}); err != nil {
			return fmt.Errorf("save topic %s: %w", topic.Slug, err)
		}
	}
	return nil
}
