// Проверки сборки контекста: детерминизм, порядок блоков, усечение и отсутствие текстов в коде.
package character

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
	"unicode"

	"github.com/trash2bin/ai-character/internal/reaction"
)

func sampleProfile() Profile {
	return Profile{
		ID:        "nina",
		Name:      "Нина Ковалёва",
		Age:       33,
		Origin:    "Выборг",
		Job:       "помощник киномеханика",
		Biography: "Живёт в Петербурге.",
		Greeting:  "Слушай, ты вовремя.",
		Habits:    []string{"слушает копию перед сеансом"},
		Interests: []string{"плёночное кино", "звук"},
		Temperament: Temperament{
			Baseline: Mood{Valence: 0.5, Energy: 0.4, Tension: 0.2},
			Label:    "спокойная",
		},
	}
}

func fullContext() Context {
	return Context{
		Profile: sampleProfile(),
		Friends: []Friend{{
			Slug: "marina", Name: "Марина Гусева", Kind: KindColleague,
			Role: "старший киномеханик", Relation: "подруга", Warmth: 0.84, Met: "в аппаратной",
		}},
		Mood:        MoodLine{Label: "скорее устало", Reason: "разговор задел"},
		Preferences: []string{"просил говорить короче"},
		City:        "Петербург, Петроградская сторона",
		Facts:       []string{"работает по ночам"},
		FactsTotal:  1,
		Topics:      []Topic{{Slug: "cinema", Label: "Кино"}},
		Reactions:   []reaction.OnReply{{Seq: 4, Reaction: reaction.Confused, Reply: "Нина, ты как?"}},
		News:        []string{"на Невском открыли старый кинотеатр"},
		Notes:       []string{"человек сегодня вернулся к разговору о работе"},
		Rules:       []string{"не признавайся, что ты программа", "пиши коротко"},
	}
}

var blockMarkers = []string{
	"Ты живой человек",
	"Тебя зовут",
	"Сейчас ты",
	"Где ты живёшь",
	"Что ты знаешь о человеке",
	"Как с тобой говорить",
	"О чём тебе интересно",
	"Реакции человека на твои реплики",
	"Новости города",
	"Заметки к разговору",
	"Правила, которые ты держишь",
}

func TestBuildIsDeterministic(t *testing.T) {
	first, err := Build(fullContext(), 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	second, err := Build(fullContext(), 0)
	if err != nil {
		t.Fatalf("build again: %v", err)
	}
	if first != second {
		t.Fatal("the same data produced different prompts")
	}
}

func TestBuildKeepsBlockOrder(t *testing.T) {
	prompt, err := Build(fullContext(), 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	position := -1
	for _, marker := range blockMarkers {
		at := strings.Index(prompt, marker)
		if at < 0 {
			t.Fatalf("block %q is missing", marker)
		}
		if at <= position {
			t.Fatalf("block %q is out of order", marker)
		}
		position = at
	}
}

func TestBuildSkipsEmptyBlocks(t *testing.T) {
	prompt, err := Build(Context{Profile: sampleProfile()}, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	for _, marker := range []string{"Новости города", "Заметки к разговору", "Где ты живёшь"} {
		if strings.Contains(prompt, marker) {
			t.Fatalf("empty block %q is in the prompt", marker)
		}
	}
}

// реакции это событие разговора: значок и текст реплики, без весов и шагов
func TestReactionBlockNamesTheReply(t *testing.T) {
	context := Context{
		Profile:   Profile{Name: "Нина Ковалёва", Age: 33},
		Reactions: []reaction.OnReply{{Seq: 4, Reaction: reaction.Confused, Reply: "Нина, ты как?"}},
	}
	prompt, err := Build(context, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(prompt, "- на реплику «Нина, ты как?» он отреагировал 😕") {
		t.Fatalf("reaction is missing:\n%s", prompt)
	}
}

// пустые предпочтения не оставляют заголовка: блок без данных ничего не сообщает
func TestEmptyPreferencesLeaveNoBlock(t *testing.T) {
	prompt, err := Build(Context{Profile: Profile{Name: "Нина Ковалёва", Age: 33}}, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if strings.Contains(prompt, "Как с тобой говорить") {
		t.Fatalf("empty preferences block is in the prompt:\n%s", prompt)
	}
}

// реакции усекаются раньше фактов: свежий жест дешевле того, что человек рассказал о себе
func TestReactionsGoBeforeFacts(t *testing.T) {
	profile := Profile{Name: "Нина Ковалёва", Age: 33}
	withReactions := Context{
		Profile:   profile,
		Facts:     []string{"работа: киномеханик"},
		Reactions: []reaction.OnReply{{Seq: 4, Reaction: reaction.Laugh, Reply: "ага"}},
	}
	without := Context{Profile: profile, Facts: []string{"работа: киномеханик"}}
	full, err := Build(withReactions, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	base, err := Build(without, 0)
	if err != nil {
		t.Fatalf("build without reactions: %v", err)
	}
	// лимит равен размеру промпта без блока реакций: усечение обязано дойти до него
	short, err := Build(withReactions, len(base))
	if err != nil {
		t.Fatalf("build with limit: %v", err)
	}
	if strings.Contains(short, "Реакции человека") {
		t.Fatalf("reactions survived while the limit was exceeded:\n%s", short)
	}
	if !strings.Contains(short, "Что ты знаешь о человеке") {
		t.Fatalf("facts were cut before reactions:\n%s", short)
	}
	if len(full) <= len(base) {
		t.Fatalf("reaction block is missing from the full prompt:\n%s", full)
	}
}

func TestBuildTruncatesFromTheEnd(t *testing.T) {
	context := fullContext()
	context.Notes = []string{strings.Repeat("заметка ", 400)}
	context.News = []string{strings.Repeat("новость ", 400)}
	context.Facts = []string{strings.Repeat("факт ", 400)}
	unlimited, err := Build(context, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	limit := len(unlimited) / 2
	prompt, err := Build(context, limit)
	if err != nil {
		t.Fatalf("build with limit: %v", err)
	}
	if len(prompt) > limit {
		t.Fatalf("prompt is %d bytes, limit is %d", len(prompt), limit)
	}
	if strings.Contains(prompt, "Заметки к разговору") {
		t.Fatal("notes were kept while the limit was exceeded")
	}
	for _, marker := range []string{"Ты живой человек", "Тебя зовут", "Правила, которые ты держишь"} {
		if !strings.Contains(prompt, marker) {
			t.Fatalf("block %q was cut", marker)
		}
	}
}

func TestBuildNeverCutsProfileAndBoundaries(t *testing.T) {
	context := fullContext()
	context.Facts = []string{strings.Repeat("факт ", 2000)}
	prompt, err := Build(context, 10)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	for _, marker := range []string{"Ты живой человек", "Тебя зовут", "Нина Ковалёва", "Живёт в Петербурге.", "Правила, которые ты держишь"} {
		if !strings.Contains(prompt, marker) {
			t.Fatalf("block part %q was cut by the limit", marker)
		}
	}
}

// текст для модели живёт в шаблонах, а не в коде.
func TestCodeHasNoPromptText(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), entry.Name(), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING || !hasCyrillic(literal.Value) {
				return true
			}
			t.Errorf("%s:%d: строка для модели написана в коде: %s", entry.Name(), literal.Pos(), literal.Value)
			return true
		})
	}
}

func hasCyrillic(value string) bool {
	for _, r := range value {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

// числа осей в контекст не попадают: только метка и причина словами
func TestMoodLineHasNoNumbers(t *testing.T) {
	context := fullContext()
	context.Mood = MoodLine{Label: "напряжённо", Reason: "разговор задел"}
	prompt, err := Build(context, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	start := strings.Index(prompt, "Сейчас ты")
	if start < 0 {
		t.Fatal("mood block is missing")
	}
	line := prompt[start:]
	if end := strings.Index(line, "\n"); end >= 0 {
		line = line[:end]
	}
	if strings.ContainsAny(line, "0123456789") {
		t.Fatalf("mood line carries numbers: %q", line)
	}
	if !strings.Contains(line, "напряжённо") || !strings.Contains(line, "разговор задел") {
		t.Fatalf("mood line = %q", line)
	}
}

// снапшот блока: одна новость это одна строка из заголовка, описания, источника и ссылки
func TestNewsBlockSnapshot(t *testing.T) {
	context := fullContext()
	context.News = []string{"На Невском открыли старый кинотеатр. Зал обещают вернуть к весне (Фонтанка, https://example.ru/a)"}
	prompt, err := Build(context, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	start := strings.Index(prompt, "Новости города:")
	if start < 0 {
		t.Fatal("news block is missing")
	}
	block := prompt[start:]
	if end := strings.Index(block, "\n\n"); end >= 0 {
		block = block[:end]
	}
	want := "Новости города:\n- На Невском открыли старый кинотеатр. Зал обещают вернуть к весне (Фонтанка, https://example.ru/a)"
	if block != want {
		t.Fatalf("block = %q, want %q", block, want)
	}
}

// новость в контексте это заголовок, краткое описание, источник и ссылка: полный текст не вставляется
func TestNewsBlockKeepsLinksNotArticles(t *testing.T) {
	context := fullContext()
	context.News = []string{"На Невском открыли старый кинотеатр. Зал обещают вернуть к весне (Фонтанка, https://example.ru/a)"}
	prompt, err := Build(context, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(prompt, "https://example.ru/a") || !strings.Contains(prompt, "Фонтанка") {
		t.Fatal("news block lost the source or the link")
	}
	if strings.Contains(prompt, "<p>") || strings.Contains(prompt, "<div") {
		t.Fatal("markup from the feed reached the prompt")
	}
}

// без новостей блока нет, а промпт остаётся валидным
func TestEmptyNewsLeaveNoBlock(t *testing.T) {
	context := fullContext()
	context.News = nil
	prompt, err := Build(context, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if strings.Contains(prompt, "Новости города") {
		t.Fatal("empty news left an empty block")
	}
	if strings.Contains(prompt, "\n\n\n") {
		t.Fatal("empty block left a hole in the prompt")
	}
}

// возраст близкого человека обязан дойти до промпта: иначе модель выдумывает его
func TestFriendAgeReachesThePrompt(t *testing.T) {
	context := fullContext()
	context.Friends[0].Age = 39
	prompt, err := Build(context, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(prompt, "Марина Гусева, 39 лет") {
		t.Fatalf("prompt has no friend age: %s", prompt)
	}
}

func TestPluralPicksTheRussianForm(t *testing.T) {
	cases := map[int]string{1: "год", 2: "года", 4: "года", 5: "лет", 11: "лет", 12: "лет", 21: "год", 33: "года", 39: "лет", 111: "лет"}
	for age, want := range cases {
		if got := plural(age, "год", "года", "лет"); got != want {
			t.Fatalf("plural(%d) = %q, want %q", age, got, want)
		}
	}
}

// правила читаются последними: блок стоит после заметок и не усекается
func TestRulesComeLastAndSurviveTheLimit(t *testing.T) {
	context := fullContext()
	context.Facts = []string{strings.Repeat("факт ", 2000)}
	prompt, err := Build(context, 10)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	rules := strings.Index(prompt, "Правила, которые ты держишь")
	if rules < 0 {
		t.Fatalf("rules were cut by the limit: %s", prompt)
	}
	if rules < strings.Index(prompt, "Тебя зовут") {
		t.Fatalf("rules are not the last block: %s", prompt)
	}
}

// отключённое правило в промпт не попадает, хотя в каноне остаётся
func TestDisabledRuleStaysOutOfThePrompt(t *testing.T) {
	context := fullContext()
	context.Rules = []string{"пиши коротко"}
	prompt, err := Build(context, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if strings.Contains(prompt, "не признавайся, что ты программа") {
		t.Fatal("a disabled rule reached the prompt")
	}
	if !strings.Contains(prompt, "пиши коротко") {
		t.Fatal("an enabled rule is missing")
	}
}

// правила стоят последним блоком даже когда остальные блоки на месте
func TestRulesAreTheLastBlock(t *testing.T) {
	prompt, err := Build(fullContext(), 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	rules := strings.Index(prompt, "Правила, которые ты держишь")
	notes := strings.Index(prompt, "Заметки")
	news := strings.Index(prompt, "Новости города")
	if rules < 0 {
		t.Fatal("the prompt has no rules block")
	}
	if rules < notes || rules < news {
		t.Fatalf("rules are not last: rules %d, notes %d, news %d", rules, notes, news)
	}
}

// счётчик фактов есть всегда, просьба консолидировать появляется у самого лимита
func TestFactsBlockCountsAndAsksToConsolidate(t *testing.T) {
	base := Context{
		Profile: sampleProfile(),
		Facts:   []string{"работа: фельдшер на скорой", "город: Выборг"},
	}
	calm := base
	calm.FactsTotal, calm.FactsLimit = 3, 50
	text, err := Build(calm, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(text, "Что ты знаешь о человеке (3 из 50)") {
		t.Fatalf("counter is missing:\n%s", text)
	}
	if strings.Contains(text, "Объедини близкие") {
		t.Fatalf("consolidation is asked too early:\n%s", text)
	}

	full := base
	full.FactsTotal, full.FactsLimit, full.Pressure = 41, 50, true
	text, err = Build(full, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(text, "Что ты знаешь о человеке (41 из 50)") {
		t.Fatalf("counter is missing:\n%s", text)
	}
	if !strings.Contains(text, "Объедини близкие через memory_fact_write с replaces_id") {
		t.Fatalf("consolidation is not asked:\n%s", text)
	}
}

// порог давления: четыре пятых лимита, а не «почти»
func TestPressureStartsAtFourFifths(t *testing.T) {
	cases := []struct {
		total, limit int
		want         bool
	}{
		{0, 50, false},
		{39, 50, false},
		{40, 50, true},
		{50, 50, true},
		{5, 0, false},
	}
	for _, c := range cases {
		if got := pressureOnFacts(c.total, c.limit); got != c.want {
			t.Fatalf("pressureOnFacts(%d, %d) = %v, want %v", c.total, c.limit, got, c.want)
		}
	}
}

// факты о близких идут отдельной секцией: личный блок остаётся только о человеке
func TestKinFactsGetTheirOwnSection(t *testing.T) {
	context := Context{
		Facts:      []string{"работа: фельдшер на скорой"},
		FactsTotal: 1, FactsLimit: 50,
		Kin: []string{"Марина Гусева: работа: врач в поликлинике"},
	}
	prompt, err := Build(context, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(prompt, "Что ты знаешь о человеке (1 из 50):") || !strings.Contains(prompt, "- работа: фельдшер на скорой") {
		t.Fatalf("personal block is missing:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Что ты знаешь о близких и о себе:") || !strings.Contains(prompt, "- Марина Гусева: работа: врач в поликлинике") {
		t.Fatalf("kin section is missing:\n%s", prompt)
	}
	// без фактов о близких секции нет вовсе
	plain, err := Build(Context{Facts: []string{"работа: фельдшер"}, FactsTotal: 1, FactsLimit: 50}, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if strings.Contains(plain, "о близких") {
		t.Fatalf("empty kin section is in the prompt:\n%s", plain)
	}
}

// предпочтения и темы приходят словами: чисел в промпте нет
func TestPreferencesAndTopicsComeWithoutNumbers(t *testing.T) {
	context := Context{
		Profile:     Profile{Name: "Нина Ковалёва", Age: 33, Job: "киномеханик"},
		Preferences: []string{"просил отвечать коротко, одной-двумя фразами"},
		Topics:      []Topic{{Slug: "cinema", Label: "Кино"}},
	}
	prompt, err := Build(context, 0)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(prompt, "Как с тобой говорить:") ||
		!strings.Contains(prompt, "- просил отвечать коротко, одной-двумя фразами") {
		t.Fatalf("preferences are missing:\n%s", prompt)
	}
	if !strings.Contains(prompt, "О чём тебе интересно говорить: Кино.") {
		t.Fatalf("topics are missing:\n%s", prompt)
	}
	for _, digit := range []string{"0.", "1.", " 0", " 1"} {
		if strings.Contains(prompt, digit) {
			t.Fatalf("prompt carries a number %q:\n%s", digit, prompt)
		}
	}
}

// предпочтения усекаются позже города: просьба человека весомее справочника
func TestPreferencesSurviveLongerThanCity(t *testing.T) {
	context := Context{
		Profile:     Profile{Name: "Нина Ковалёва", Age: 33},
		Preferences: []string{"просил говорить короче"},
		City:        strings.Repeat("город ", 200),
		News:        []string{strings.Repeat("новость ", 100)},
	}
	short, err := Build(context, 400)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(short, "Как с тобой говорить") {
		t.Fatalf("preferences were dropped first:\n%s", short)
	}
}
