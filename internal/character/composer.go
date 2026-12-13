// Чтение канона и то, что от него нужно остальному приложению: промпт, карточка, первая реплика.
package character

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/trash2bin/ai-character/internal/city"

	"github.com/trash2bin/ai-character/internal/reaction"
)

// то, что нужно сборке контекста от хранилища.
type Reader interface {
	Character(ctx context.Context, id string) (Profile, error)
	Friends(ctx context.Context, id string) ([]Friend, error)
	Topics(ctx context.Context, id string) ([]Topic, error)
	Rules(ctx context.Context, id string) ([]Rule, error)
	AllRules(ctx context.Context, id string) ([]Rule, error)
	CurrentVersion(ctx context.Context, id string) (int, error)
}

// карточка персонажа для фронта: профиль, друзья и действующая версия.
type Card struct {
	Profile Profile  `json:"profile"`
	Friends []Friend `json:"friends"`
	Topics  []Topic  `json:"topics"`
	Version int      `json:"version"`
}

// то, что нужно правке канона: снимок действующей версии и его сохранение.
type Writer interface {
	CurrentVersion(ctx context.Context, id string) (int, error)
	LoadSnapshot(ctx context.Context, id string, version int) (Snapshot, error)
	SaveCharacter(ctx context.Context, snapshot Snapshot) (int, bool, error)
}

// сколько последних реакций попадает в контекст: свежие важнее старых.
const reactionsLimit = 5

// места в блоке города ограничены: модель видит знакомые адреса, а не весь справочник.
const cityPlacesLimit = 8

// даёт метку настроения и причину последнего изменения.
type MoodReader interface {
	MoodLine(ctx context.Context, characterID string) (MoodLine, error)
}

// скрытый поток: заметки о событиях жизни, которых человек не видит.
type NotesReader interface {
	NoteLines(ctx context.Context, conversationID string, limit int) ([]string, error)
}

// факты для контекста: о человеке, о близких и о манере раздельно, счёт только по первым.
type PromptFacts struct {
	About  []string
	Kin    []string
	Manner []string
	Total  int
	Limit  int
}

// город персонажа: профиль из справочника и знакомые места, а не строка в коде.
type CityReader interface {
	CityProfile(ctx context.Context) (city.Profile, error)
	CityPlaces(ctx context.Context, filter city.PlaceFilter) ([]city.Place, error)
}

// реакции человека на реплики персонажа: они приходят в контекст событием, а не числами.
type ReactionsReader interface {
	ReactionsForPrompt(ctx context.Context, conversationID string, limit int) ([]reaction.OnReply, error)
}

type FactsReader interface {
	FactsForPrompt(ctx context.Context, conversationID string, limit int) (PromptFacts, error)
}

type Composer struct {
	Reader Reader
	// Writer необязателен: без него правки канона из приёмки недоступны.
	Writer Writer
	// Mood необязателен: без него в контексте нет строки настроения.
	Mood MoodReader
	// Notes необязателен: без него в контексте нет скрытых заметок.
	Notes NotesReader
	// NotesLimit ограничивает блок заметок: они не сжимаются сводкой.
	NotesLimit int
	// Facts необязателен: без него в контексте нет фактов о человеке.
	Facts FactsReader
	// FactsLimit это потолок активных фактов, от него считается давление на лимит.
	FactsLimit int
	// Reactions необязателен: без него в контексте нет реакций на реплики.
	Reactions ReactionsReader
	// City необязателен: без него в контексте нет блока города.
	City CityReader
	// Log необязателен: без него причины пропущенных блоков не видны
	Log   *slog.Logger
	ID    string
	Limit int
}

// правит приветствие в действующем снимке: изменение создаёт новую версию канона.
func (c *Composer) SetGreeting(ctx context.Context, greeting string) (int, error) {
	if c.Writer == nil {
		return 0, ErrNotFound
	}
	text := strings.TrimSpace(greeting)
	if text == "" {
		return 0, fmt.Errorf("%w: greeting is required", ErrInvalid)
	}
	version, err := c.Writer.CurrentVersion(ctx, c.ID)
	if err != nil {
		return 0, err
	}
	snapshot, err := c.Writer.LoadSnapshot(ctx, c.ID, version)
	if err != nil {
		return 0, err
	}
	snapshot.Profile.Greeting = text
	saved, _, err := c.Writer.SaveCharacter(ctx, snapshot)
	if err != nil {
		return 0, err
	}
	return saved, nil
}

// правила для приёмки: отключённые тоже, иначе их нечем включить обратно.
func (c *Composer) Rules(ctx context.Context) ([]Rule, error) {
	return c.Reader.AllRules(ctx, c.ID)
}

// замена списка правил: порядок задаётся позицией, правило без имени получает номер.
func (c *Composer) SetRules(ctx context.Context, rules []Rule) (int, error) {
	if c.Writer == nil {
		return 0, ErrNotFound
	}
	version, err := c.Writer.CurrentVersion(ctx, c.ID)
	if err != nil {
		return 0, err
	}
	snapshot, err := c.Writer.LoadSnapshot(ctx, c.ID, version)
	if err != nil {
		return 0, err
	}
	snapshot.Rules = normalizeRules(rules)
	saved, _, err := c.Writer.SaveCharacter(ctx, snapshot)
	if err != nil {
		return 0, err
	}
	return saved, nil
}

func normalizeRules(rules []Rule) []Rule {
	normalized := make([]Rule, 0, len(rules))
	taken := make(map[string]bool, len(rules))
	for _, rule := range rules {
		text := strings.TrimSpace(rule.Text)
		if text == "" {
			continue
		}
		slug := strings.TrimSpace(rule.Slug)
		if slug == "" {
			// номер правила не должен совпасть с уже занятым именем
			for number := len(normalized) + 1; ; number++ {
				candidate := fmt.Sprintf("rule-%d", number)
				if !taken[candidate] {
					slug = candidate
					break
				}
			}
		}
		taken[slug] = true
		normalized = append(normalized, Rule{
			Slug: slug, Text: text, Enabled: rule.Enabled, Position: len(normalized) + 1,
		})
	}
	return normalized
}

// просит консолидировать с четырёх пятых лимита: раньше просьба мешает.
func pressureOnFacts(total, limit int) bool {
	return limit > 0 && total*5 >= limit*4
}

// собирает промпт и сообщает версию канона, по которой он собран.
func (c *Composer) Prompt(ctx context.Context, conversationID string) (string, int, error) {
	snapshot, version, err := c.load(ctx)
	if err != nil {
		return "", 0, err
	}
	context := Context{
		Profile: snapshot.Profile,
		Friends: snapshot.Friends,
		Topics:  snapshot.Topics,
		Rules:   snapshot.EnabledRules(),
	}
	if c.Mood != nil {
		// без строки настроения разговор продолжается: блок необязателен, как и остальные
		if line, err := c.Mood.MoodLine(ctx, c.ID); err == nil {
			context.Mood = line
		}
	}
	if c.Facts != nil && conversationID != "" {
		limit := c.FactsLimit
		if limit <= 0 {
			limit = 50
		}
		// факты не блокируют ответ: без них блок просто отсутствует
		if facts, err := c.Facts.FactsForPrompt(ctx, conversationID, limit); err == nil {
			context.Facts, context.Kin = facts.About, facts.Kin
			context.Preferences = facts.Manner
			context.FactsTotal, context.FactsLimit = facts.Total, limit
			context.Pressure = pressureOnFacts(facts.Total, limit)
		} else if c.Log != nil {
			c.Log.Warn("facts are not in the context", "conversation", conversationID, "error", err)
		}
	}
	if c.City != nil {
		// город не блокирует ответ: без справочника блок просто отсутствует
		if profile, err := c.City.CityProfile(ctx); err == nil {
			context.City = c.cityContext(ctx, profile)
		} else if c.Log != nil {
			c.Log.Warn("city is not in the context", "error", err)
		}
	}
	if c.Reactions != nil && conversationID != "" {
		// реакции не блокируют ответ: без них блок просто отсутствует
		if lines, err := c.Reactions.ReactionsForPrompt(ctx, conversationID, reactionsLimit); err == nil {
			context.Reactions = lines
		} else if c.Log != nil {
			c.Log.Warn("reactions are not in the context", "conversation", conversationID, "error", err)
		}
	}
	if c.Notes != nil && conversationID != "" {
		limit := c.NotesLimit
		if limit <= 0 {
			limit = 20
		}
		if lines, err := c.Notes.NoteLines(ctx, conversationID, limit); err == nil {
			context.Notes = lines
		} else if c.Log != nil {
			c.Log.Warn("notes are not in the context", "conversation", conversationID, "error", err)
		}
	}
	text, err := Build(context, c.Limit)
	if err != nil {
		return "", 0, err
	}
	return text, version, nil
}

func (c *Composer) Card(ctx context.Context) (Card, error) {
	snapshot, version, err := c.load(ctx)
	if err != nil {
		return Card{}, err
	}
	return Card{Profile: snapshot.Profile, Friends: snapshot.Friends, Topics: snapshot.Topics, Version: version}, nil
}

// первая реплика приходит из канона: модель её не сочиняет.
func (c *Composer) Opening(ctx context.Context) (string, error) {
	profile, err := c.Reader.Character(ctx, c.ID)
	if err != nil {
		return "", fmt.Errorf("load character: %w", err)
	}
	return profile.Greeting, nil
}

func (c *Composer) load(ctx context.Context) (Snapshot, int, error) {
	profile, err := c.Reader.Character(ctx, c.ID)
	if err != nil {
		return Snapshot{}, 0, fmt.Errorf("load character: %w", err)
	}
	friends, err := c.Reader.Friends(ctx, c.ID)
	if err != nil {
		return Snapshot{}, 0, fmt.Errorf("load friends: %w", err)
	}
	topics, err := c.Reader.Topics(ctx, c.ID)
	if err != nil {
		return Snapshot{}, 0, fmt.Errorf("load topics: %w", err)
	}
	rules, err := c.Reader.Rules(ctx, c.ID)
	if err != nil {
		return Snapshot{}, 0, fmt.Errorf("load rules: %w", err)
	}
	version, err := c.Reader.CurrentVersion(ctx, c.ID)
	if err != nil {
		return Snapshot{}, 0, fmt.Errorf("load version: %w", err)
	}
	return Snapshot{Profile: profile, Friends: friends, Topics: topics, Rules: rules}, version, nil
}

func (c *Composer) cityContext(ctx context.Context, profile city.Profile) CityContext {
	context := CityContext{Name: profile.Name, Country: profile.Country}
	// блок собирается по названию: пустой профиль это заглушка миграции, её в промпт не пускаем
	if profile.Name == "" {
		return CityContext{}
	}
	places, err := c.City.CityPlaces(ctx, city.PlaceFilter{})
	if err != nil {
		if c.Log != nil {
			c.Log.Warn("city places are not in the context", "error", err)
		}
		return context
	}
	for _, place := range places {
		if len(context.Places) == cityPlacesLimit {
			break
		}
		if place.District == "" {
			context.Places = append(context.Places, place.Name)
			continue
		}
		context.Places = append(context.Places, place.Name+" ("+place.District+")")
	}
	return context
}
