// Конфигурация из окружения: группы параметров, маска секретов и валидация на старте.
// Load собирает все проблемы разом, Secret не печатает реальное значение.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/trash2bin/ai-character/internal/compaction"
)

// Secret печатается и сериализуется как маска, чтобы ключи не утекали в логи
type Secret string

const maskedSecret = "***"

func (s Secret) String() string { return maskedSecret }

func (s Secret) GoString() string { return maskedSecret }

func (s Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + maskedSecret + `"`), nil }

func (s Secret) Value() string { return string(s) }

type Config struct {
	HTTP       HTTP
	DB         DB
	Auth       Auth
	LLM        LLM
	Compaction Compaction
	Budget     Budget
	Jobs       Jobs
	Queue      Queue
	Character  Character
	Life       Life
	Mood       Mood
	News       News
	Embedding  Embedding
	Memory     Memory
	// инструменты приёмки обслуживаются только при включённом флаге
	Admin bool
}

type HTTP struct {
	Addr            string
	ShutdownTimeout time.Duration
	ReadyTimeout    time.Duration
	BodyLimit       int64
}

type DB struct {
	DSN            Secret
	MaxConns       int32
	MinConns       int32
	ConnectTimeout time.Duration
}

type Auth struct {
	CookieName string
	SignKey    Secret
	TTL        time.Duration
}

type LLM struct {
	BaseURL         string
	APIKey          Secret
	ChatModel       string
	BackgroundModel string
	Timeout         time.Duration
	// цены нужны бюджету по стоимости; ноль означает «провайдер не тарифицирует»
	InputPerMillion     float64
	OutputPerMillion    float64
	ReasoningPerMillion float64
}

type Budget struct {
	MaxTurns     int
	MaxToolCalls int
	MaxCostUSD   float64
	MaxDuration  time.Duration
	Thinking     string
}

// бюджет вложенного прогона: туров мало, потому что задача структурная.
type Jobs struct {
	MaxTurns int
}

// канон персонажа и предел объёма системного промпта.
type Character struct {
	ID          string
	PromptBytes int
}

// жизнь персонажа: слот это час в таймзоне города, догон ограничен лимитом публикаций.
type Life struct {
	Timezone          string
	MaxPublications   int
	QuietHours        int
	MaxCatchUpSlots   int
	GenerationTimeout time.Duration
}

type Mood struct {
	HalfLife           time.Duration
	MaxDeltaPerTurn    float64
	JournalThreshold   float64
	MaxCallsPerSession int
}

type News struct {
	TTL        time.Duration
	Timeout    time.Duration
	Window     time.Duration
	Limit      int
	MaxItems   int
	Candidates int
	RetryAfter time.Duration
}

// память: провайдер эмбеддингов один, модель пустая выключает поиск по индексу.
type Embedding struct {
	BaseURL string
	APIKey  Secret
	Model   string
	Dims    int
	Timeout time.Duration
}

type Memory struct {
	MaxCallsPerSession int
	MaxFacts           int
	SearchLimit        int
	MinSimilarity      float64
	EpisodeMessages    int
}

type Compaction struct {
	HardTokens     int
	SoftTokens     int
	IdleBeforeSoft time.Duration
	TailMessages   int
	TailTokens     int
	MaxTurns       int
	MaxNotes       int
	MaxThreads     int
	MaxNarrative   int
	Tick           time.Duration
}

type Queue struct {
	Tick time.Duration
}

var thinkingLevels = map[string]bool{"minimal": true, "low": true, "medium": true, "high": true, "max": true}

type Lookup func(string) (string, bool)

func FromEnv() Lookup {
	return func(key string) (string, bool) {
		v, ok := os.LookupEnv(key)
		if !ok {
			return "", false
		}
		v = strings.TrimSpace(v)
		if v == "" {
			return "", false
		}
		return v, true
	}
}

func Load(lookup Lookup) (Config, error) {
	if lookup == nil {
		return Config{}, errors.New("config: lookup is nil")
	}
	r := reader{lookup: lookup}

	cfg := Config{
		HTTP: HTTP{
			Addr:            r.str("HTTP_ADDR", ":8080"),
			ShutdownTimeout: r.duration("HTTP_SHUTDOWN_TIMEOUT", 10*time.Second),
			ReadyTimeout:    r.duration("HTTP_READY_TIMEOUT", 2*time.Second),
			BodyLimit:       r.bytes("HTTP_MAX_BODY_BYTES", 64<<10),
		},
		DB: r.db(),
		Auth: Auth{
			CookieName: r.str("AUTH_COOKIE_NAME", "ch_uid"),
			SignKey:    Secret(r.required("AUTH_SIGN_KEY")),
			TTL:        r.duration("AUTH_COOKIE_TTL", 365*24*time.Hour),
		},
		LLM: LLM{
			BaseURL:             r.required("LLM_BASE_URL"),
			APIKey:              Secret(r.required("LLM_API_KEY")),
			ChatModel:           r.required("LLM_CHAT_MODEL"),
			BackgroundModel:     r.str("LLM_BACKGROUND_MODEL", ""),
			Timeout:             r.duration("LLM_TIMEOUT", 60*time.Second),
			InputPerMillion:     r.float("LLM_INPUT_PER_MILLION", 0),
			OutputPerMillion:    r.float("LLM_OUTPUT_PER_MILLION", 0),
			ReasoningPerMillion: r.float("LLM_REASONING_PER_MILLION", 0),
		},
		Compaction: Compaction{
			HardTokens:     r.integer("COMPACTION_HARD_TOKENS", 40000),
			SoftTokens:     r.integer("COMPACTION_SOFT_TOKENS", 30000),
			IdleBeforeSoft: r.duration("COMPACTION_IDLE_BEFORE_SOFT", 30*time.Minute),
			TailMessages:   r.integer("COMPACTION_TAIL_MESSAGES", 20),
			TailTokens:     r.integer("COMPACTION_TAIL_TOKENS", 10000),
			MaxTurns:       r.integer("COMPACTION_MAX_TURNS", 5),
			MaxNotes:       r.integer("COMPACTION_MAX_NOTES", 20),
			MaxThreads:     r.integer("COMPACTION_MAX_THREADS", 10),
			MaxNarrative:   r.integer("COMPACTION_MAX_NARRATIVE", 1200),
			Tick:           r.duration("COMPACTION_TICK", 5*time.Minute),
		},
		Jobs: Jobs{
			MaxTurns: r.integer("JOB_MAX_TURNS", 4),
		},
		Queue: Queue{
			Tick: r.duration("QUEUE_TICK", 5*time.Second),
		},
		Character: Character{
			ID:          r.str("CHARACTER_ID", "nina"),
			PromptBytes: r.integer("PROMPT_MAX_BYTES", 12000),
		},
		Life: Life{
			Timezone:          r.str("LIFE_TIMEZONE", "Europe/Moscow"),
			MaxPublications:   r.integer("LIFE_MAX_PUBLICATIONS", 3),
			QuietHours:        r.integer("LIFE_QUIET_HOURS", 2),
			MaxCatchUpSlots:   r.integer("LIFE_MAX_CATCHUP_SLOTS", 168),
			GenerationTimeout: r.duration("LIFE_GENERATION_TIMEOUT", 20*time.Second),
		},
		Mood: Mood{
			HalfLife:           r.duration("MOOD_HALF_LIFE", 12*time.Hour),
			MaxDeltaPerTurn:    r.float("MOOD_MAX_DELTA_PER_TURN", 0.15),
			JournalThreshold:   r.float("MOOD_JOURNAL_THRESHOLD", 0.02),
			MaxCallsPerSession: r.integer("MOOD_MAX_CALLS_PER_SESSION", 3),
		},
		News: News{
			TTL:        r.duration("NEWS_TTL", 30*time.Minute),
			Timeout:    r.duration("NEWS_TIMEOUT", 10*time.Second),
			Window:     r.duration("NEWS_WINDOW", 72*time.Hour),
			Limit:      r.integer("NEWS_LIMIT", 5),
			MaxItems:   r.integer("NEWS_MAX_ITEMS", 50),
			Candidates: r.integer("NEWS_CANDIDATES", 200),
			RetryAfter: r.duration("NEWS_RETRY_AFTER", 5*time.Minute),
		},
		Embedding: Embedding{
			BaseURL: r.str("EMBEDDING_BASE_URL", ""),
			APIKey:  Secret(r.str("EMBEDDING_API_KEY", "")),
			Model:   r.str("EMBEDDING_MODEL", ""),
			Dims:    r.integer("EMBEDDING_DIMS", 1536),
			Timeout: r.duration("EMBEDDING_TIMEOUT", 15*time.Second),
		},
		Memory: Memory{
			MaxCallsPerSession: r.integer("MEMORY_MAX_CALLS_PER_SESSION", 5),
			MaxFacts:           r.integer("MEMORY_MAX_FACTS", 50),
			SearchLimit:        r.integer("MEMORY_SEARCH_LIMIT", 5),
			MinSimilarity:      r.float("MEMORY_MIN_SIMILARITY", 0.25),
			EpisodeMessages:    r.integer("MEMORY_EPISODE_MESSAGES", 6),
		},
		Admin: r.boolean("ADMIN_MODE", false),
		Budget: Budget{
			MaxTurns:     r.integer("BUDGET_MAX_TURNS", 20),
			MaxToolCalls: r.integer("BUDGET_MAX_TOOL_CALLS", 50),
			MaxCostUSD:   r.float("BUDGET_MAX_COST_USD", 0.5),
			MaxDuration:  r.duration("BUDGET_MAX_DURATION", 10*time.Minute),
			Thinking:     r.str("BUDGET_THINKING", "medium"),
		},
	}

	if cfg.LLM.BackgroundModel == "" {
		cfg.LLM.BackgroundModel = cfg.LLM.ChatModel
	}

	r.check(len([]byte(cfg.Auth.SignKey.Value())) >= 32, "AUTH_SIGN_KEY must be at least 32 bytes")
	r.check(cfg.HTTP.ShutdownTimeout > 0, "HTTP_SHUTDOWN_TIMEOUT must be positive")
	r.check(cfg.Life.GenerationTimeout > 0, "LIFE_GENERATION_TIMEOUT must be positive")
	r.check(cfg.HTTP.ReadyTimeout > 0, "HTTP_READY_TIMEOUT must be positive")
	r.check(cfg.HTTP.BodyLimit > 0, "HTTP_MAX_BODY_BYTES must be positive")
	r.check(cfg.LLM.Timeout > 0, "LLM_TIMEOUT must be positive")
	r.check(cfg.LLM.InputPerMillion >= 0, "LLM_INPUT_PER_MILLION cannot be negative")
	r.check(cfg.LLM.OutputPerMillion >= 0, "LLM_OUTPUT_PER_MILLION cannot be negative")
	r.check(cfg.LLM.ReasoningPerMillion >= 0, "LLM_REASONING_PER_MILLION cannot be negative")
	r.check(cfg.Auth.TTL > 0, "AUTH_COOKIE_TTL must be positive")
	r.check(cfg.Compaction.IdleBeforeSoft > 0, "COMPACTION_IDLE_BEFORE_SOFT must be positive")
	r.check(cfg.Compaction.MaxTurns > 0, "COMPACTION_MAX_TURNS must be positive")
	r.check(cfg.Compaction.Thresholds().Validate() == nil, "compaction thresholds must agree: tail fits in half of soft, hard covers soft plus tail")
	r.check(cfg.Budget.MaxTurns > 0, "BUDGET_MAX_TURNS must be positive")
	r.check(cfg.Budget.MaxToolCalls > 0, "BUDGET_MAX_TOOL_CALLS must be positive")
	r.check(cfg.Budget.MaxCostUSD > 0, "BUDGET_MAX_COST_USD must be positive")
	r.check(cfg.Budget.MaxDuration > 0, "BUDGET_MAX_DURATION must be positive")
	r.check(cfg.Jobs.MaxTurns > 0, "JOB_MAX_TURNS must be positive")
	r.check(cfg.Character.ID != "", "CHARACTER_ID must not be empty")
	r.check(cfg.Character.PromptBytes > 0, "PROMPT_MAX_BYTES must be positive")
	r.check(cfg.Life.MaxPublications > 0, "LIFE_MAX_PUBLICATIONS must be positive")
	r.check(cfg.Life.QuietHours >= 0, "LIFE_QUIET_HOURS must not be negative")
	r.check(cfg.Life.MaxCatchUpSlots > 0 && cfg.Life.MaxCatchUpSlots <= 24*30, "LIFE_MAX_CATCHUP_SLOTS must be positive and at most a month of hours")
	if _, err := time.LoadLocation(cfg.Life.Timezone); err != nil {
		r.check(false, "LIFE_TIMEZONE must be a known IANA zone")
	}
	r.check(cfg.Mood.HalfLife > 0, "MOOD_HALF_LIFE must be positive")
	r.check(cfg.Mood.MaxDeltaPerTurn > 0 && cfg.Mood.MaxDeltaPerTurn <= 1, "MOOD_MAX_DELTA_PER_TURN must be within 0..1")
	r.check(cfg.Mood.JournalThreshold >= 0 && cfg.Mood.JournalThreshold < 1, "MOOD_JOURNAL_THRESHOLD must be within 0..1")
	r.check(cfg.Mood.MaxCallsPerSession > 0, "MOOD_MAX_CALLS_PER_SESSION must be positive")
	r.check(cfg.News.TTL > 0, "NEWS_TTL must be positive")
	r.check(cfg.News.Timeout > 0, "NEWS_TIMEOUT must be positive")
	r.check(cfg.News.Window > 0, "NEWS_WINDOW must be positive")
	r.check(cfg.News.Limit > 0 && cfg.News.Limit <= 20, "NEWS_LIMIT must be within 1..20")
	r.check(cfg.News.MaxItems > 0, "NEWS_MAX_ITEMS must be positive")
	r.check(cfg.News.Candidates >= cfg.News.Limit, "NEWS_CANDIDATES must not be smaller than NEWS_LIMIT")
	r.check(cfg.News.RetryAfter >= 0, "NEWS_RETRY_AFTER must not be negative")
	// провайдер эмбеддингов по умолчанию тот же, что у модели: ключ и адрес совпадают
	if cfg.Embedding.BaseURL == "" {
		cfg.Embedding.BaseURL = cfg.LLM.BaseURL
	}
	if cfg.Embedding.APIKey == "" {
		cfg.Embedding.APIKey = cfg.LLM.APIKey
	}
	if cfg.Embedding.Model != "" {
		r.check(cfg.Embedding.Dims > 0, "EMBEDDING_DIMS must be positive")
		r.check(cfg.Embedding.Timeout > 0, "EMBEDDING_TIMEOUT must be positive")
		if u, err := url.Parse(cfg.Embedding.BaseURL); err == nil {
			r.check(u.Scheme != "" && u.Host != "", "EMBEDDING_BASE_URL must be absolute")
		}
	}
	r.check(cfg.Memory.MaxCallsPerSession > 0, "MEMORY_MAX_CALLS_PER_SESSION must be positive")
	r.check(cfg.Memory.MaxFacts > 0, "MEMORY_MAX_FACTS must be positive")
	r.check(cfg.Memory.SearchLimit > 0 && cfg.Memory.SearchLimit <= 20, "MEMORY_SEARCH_LIMIT must be within 1..20")
	r.check(cfg.Memory.MinSimilarity >= -1 && cfg.Memory.MinSimilarity <= 1, "MEMORY_MIN_SIMILARITY must be within -1..1")
	r.check(cfg.Memory.EpisodeMessages > 1, "MEMORY_EPISODE_MESSAGES must be greater than one")
	r.check(thinkingLevels[cfg.Budget.Thinking], "BUDGET_THINKING must be one of minimal, low, medium, high, max")
	if u, err := url.Parse(cfg.LLM.BaseURL); err == nil {
		r.check(u.Scheme != "" && u.Host != "", "LLM_BASE_URL must be absolute")
	}

	if len(r.problems) > 0 {
		return Config{}, fmt.Errorf("config: %s", strings.Join(r.problems, "; "))
	}
	return cfg, nil
}

type reader struct {
	lookup   Lookup
	problems []string
}

// читает только настройки базы: команде миграций ключи LLM не нужны.
func LoadDB(lookup Lookup) (DB, error) {
	if lookup == nil {
		return DB{}, errors.New("config: lookup is nil")
	}
	r := reader{lookup: lookup}
	cfg := r.db()
	if len(r.problems) > 0 {
		return DB{}, fmt.Errorf("config: %s", strings.Join(r.problems, "; "))
	}
	return cfg, nil
}

func (r *reader) db() DB {
	cfg := DB{
		DSN:            Secret(r.required("DATABASE_URL")),
		MaxConns:       int32(r.integer("DB_MAX_CONNS", 8)),
		MinConns:       int32(r.integer("DB_MIN_CONNS", 1)),
		ConnectTimeout: r.duration("DB_CONNECT_TIMEOUT", 5*time.Second),
	}
	r.check(cfg.MaxConns > 0, "DB_MAX_CONNS must be positive")
	r.check(cfg.MinConns >= 0 && cfg.MinConns <= cfg.MaxConns, "DB_MIN_CONNS must be between 0 and DB_MAX_CONNS")
	return cfg
}

func (r *reader) required(key string) string {
	v, ok := r.lookup(key)
	if !ok {
		r.problems = append(r.problems, key+" is required")
		return ""
	}
	return v
}

func (r *reader) str(key, fallback string) string {
	if v, ok := r.lookup(key); ok {
		return v
	}
	return fallback
}

func (r *reader) integer(key string, fallback int) int {
	v, ok := r.lookup(key)
	if !ok {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		r.problems = append(r.problems, key+" must be an integer")
		return fallback
	}
	return n
}

func (r *reader) bytes(key string, fallback int64) int64 {
	v, ok := r.lookup(key)
	if !ok {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		r.problems = append(r.problems, key+" must be a number of bytes")
		return fallback
	}
	return n
}

func (r *reader) float(key string, fallback float64) float64 {
	v, ok := r.lookup(key)
	if !ok {
		return fallback
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		r.problems = append(r.problems, key+" must be a number")
		return fallback
	}
	return n
}

func (r *reader) boolean(key string, fallback bool) bool {
	v, ok := r.lookup(key)
	if !ok {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		r.problems = append(r.problems, key+" must be true or false")
		return fallback
	}
	return b
}

func (r *reader) duration(key string, fallback time.Duration) time.Duration {
	v, ok := r.lookup(key)
	if !ok {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		r.problems = append(r.problems, key+" must be a duration like 30m")
		return fallback
	}
	return d
}

func (r *reader) check(ok bool, problem string) {
	if !ok {
		r.problems = append(r.problems, problem)
	}
}

// пороги сжатия в терминах домена: связи между ними проверяются в одном месте.
func (c Compaction) Thresholds() compaction.Settings {
	return compaction.Settings{
		SoftTokens:       c.SoftTokens,
		HardTokens:       c.HardTokens,
		TailMessages:     c.TailMessages,
		TailBudgetTokens: c.TailTokens,
		MaxNotes:         c.MaxNotes,
		MaxThreads:       c.MaxThreads,
		MaxNarrative:     c.MaxNarrative,
		Idle:             c.IdleBeforeSoft,
		Tick:             c.Tick,
	}
}
