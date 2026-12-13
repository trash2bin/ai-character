// Сборка системного промпта из блоков фиксированного порядка с усечением по объявленному приоритету.
package character

import (
	"embed"
	"fmt"
	"strings"
	"text/template"

	"github.com/trash2bin/ai-character/internal/reaction"
)

//go:embed prompts/*.tmpl
var prompts embed.FS

const blockSeparator = "\n\n"

// порядок блоков в промпте и порядок их усечения — контракт, а не настройка.
var (
	blockOrder    = []string{"boundaries", "profile", "mood", "city", "facts", "preferences", "topics", "reactions", "notes", "rules"}
	truncateOrder = []string{"notes", "reactions", "facts", "topics", "city", "preferences", "mood"}
	untouchable   = map[string]bool{"boundaries": true, "profile": true, "rules": true}
)

// заметки и реакции копятся с каждым событием: без своего потолка они выбивают промпт за лимит
const (
	notesBudget     = 1200
	reactionsBudget = 600
)

// город персонажа: профиль из справочника и знакомые места.
type CityContext struct {
	Name    string
	Country string
	Places  []string
}

// всё, что попадает в контекст: отсутствующие данные дают пустой блок.
type Context struct {
	Profile Profile
	Friends []Friend
	Mood    MoodLine
	City    CityContext
	// Preferences это просьбы о манере, записанные фактами памяти
	Preferences []string
	Facts       []string
	// Kin это факты о персонаже и друзьях: они дополняют канон
	Kin        []string
	FactsTotal int
	// FactsLimit это потолок активных фактов, Pressure просит консолидировать
	FactsLimit int
	Pressure   bool
	Topics     []Topic
	// Reactions это реакции человека на реплики персонажа: модель решает сама, что они значат
	Reactions []reaction.OnReply
	Notes     []string
	Rules     []string
}

type profileBlock struct {
	Profile
	Friends []Friend
}

// это метка настроения и причина последнего изменения: чисел в контексте нет.
type MoodLine struct {
	Label  string
	Reason string
}

type factsBlock struct {
	Total    int
	Limit    int
	Pressure bool
	Facts    []string
	Kin      []string
}

func (c Context) blocks() (map[string]string, error) {
	active := make([]Friend, 0, len(c.Friends))
	for _, friend := range c.Friends {
		if !friend.Archived {
			active = append(active, friend)
		}
	}
	labels := make([]string, 0, len(c.Topics))
	for _, topic := range c.Topics {
		labels = append(labels, topic.Label)
	}
	data := map[string]any{
		"boundaries": struct{}{},
		"profile":    profileBlock{Profile: c.Profile, Friends: active},
	}
	// блок без данных не попадает в промпт вовсе: пустой заголовок ничего не сообщает
	if c.Mood.Label != "" {
		data["mood"] = c.Mood
	}
	if c.City.Name != "" {
		data["city"] = c.City
	}
	if len(c.Facts) > 0 || len(c.Kin) > 0 {
		data["facts"] = factsBlock{
			Total: c.FactsTotal, Limit: c.FactsLimit, Pressure: c.Pressure, Facts: c.Facts, Kin: c.Kin,
		}
	}
	if len(labels) > 0 {
		data["topics"] = map[string][]string{"Labels": labels}
	}
	if len(c.Preferences) > 0 {
		data["preferences"] = map[string][]string{"Preferences": c.Preferences}
	}
	if trimmed := trimReactions(c.Reactions, reactionsBudget); len(trimmed) > 0 {
		data["reactions"] = map[string][]reaction.OnReply{"Reactions": trimmed}
	}
	if lines := trimLines(c.Notes, notesBudget); len(lines) > 0 {
		data["notes"] = map[string][]string{"Notes": lines}
	}
	// правила читаются последними: так они держатся лучше всего
	if len(c.Rules) > 0 {
		data["rules"] = map[string][]string{"Rules": c.Rules}
	}
	blocks := make(map[string]string, len(blockOrder))
	for _, name := range blockOrder {
		value, ok := data[name]
		if !ok {
			continue
		}
		rendered, err := render(name, value)
		if err != nil {
			return nil, err
		}
		blocks[name] = rendered
	}
	return blocks, nil
}

// выбор формы слова по числу: сами слова приходят из шаблона, логика остаётся здесь.
func plural(n int, one, few, many string) string {
	if n%100 >= 11 && n%100 <= 14 {
		return many
	}
	switch n % 10 {
	case 1:
		return one
	case 2, 3, 4:
		return few
	}
	return many
}

func render(name string, data any) (string, error) {
	text, err := prompts.ReadFile("prompts/" + name + ".tmpl")
	if err != nil {
		return "", fmt.Errorf("read template %s: %w", name, err)
	}
	tmpl, err := template.New(name).Funcs(template.FuncMap{"join": strings.Join, "plural": plural}).Parse(string(text))
	if err != nil {
		return "", fmt.Errorf("parse template %s: %w", name, err)
	}
	var out strings.Builder
	if err := tmpl.Execute(&out, data); err != nil {
		return "", fmt.Errorf("render template %s: %w", name, err)
	}
	return strings.TrimSpace(out.String()), nil
}

// одинаковые данные дают одинаковый промпт; лимит меньше нуля означает «без ограничения».
func Build(c Context, limit int) (string, error) {
	blocks, err := c.blocks()
	if err != nil {
		return "", err
	}
	dropped := make(map[string]bool, len(truncateOrder))
	for limit > 0 && len(join(blocks, dropped)) > limit {
		shrunk := false
		for _, name := range truncateOrder {
			if dropped[name] || blocks[name] == "" || untouchable[name] {
				continue
			}
			dropped[name] = true
			shrunk = true
			break
		}
		if !shrunk {
			break
		}
	}
	return join(blocks, dropped), nil
}

// свежие записи важнее старых: бюджет считается с конца и по целым строкам.
func trimLines(lines []string, budget int) []string {
	if budget <= 0 {
		return lines
	}
	total, from := 0, len(lines)
	for from > 0 {
		size := len(lines[from-1])
		if total+size > budget {
			break
		}
		total += size
		from--
	}
	return lines[from:]
}

func trimReactions(reactions []reaction.OnReply, budget int) []reaction.OnReply {
	if budget <= 0 {
		return reactions
	}
	total, from := 0, len(reactions)
	for from > 0 {
		size := len(reactions[from-1].Reply)
		if total+size > budget {
			break
		}
		total += size
		from--
	}
	return reactions[from:]
}

func join(blocks map[string]string, dropped map[string]bool) string {
	parts := make([]string, 0, len(blockOrder))
	for _, name := range blockOrder {
		if dropped[name] || blocks[name] == "" {
			continue
		}
		parts = append(parts, blocks[name])
	}
	return strings.Join(parts, blockSeparator)
}
