// Сборка сервиса ядра в одной точке: конфиг, пул, хранилище, роутер моделей, тулы и фронт.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/trash2bin/agentygo/agent"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"
	llmopenai "github.com/trash2bin/agentygo/llm/openai"
	"github.com/trash2bin/agentygo/meter"
	agenttools "github.com/trash2bin/agentygo/tools"

	"github.com/trash2bin/ai-character/internal/busy"
	"github.com/trash2bin/ai-character/internal/character"
	"github.com/trash2bin/ai-character/internal/chat"
	"github.com/trash2bin/ai-character/internal/city"
	"github.com/trash2bin/ai-character/internal/compaction"
	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/jobs"
	"github.com/trash2bin/ai-character/internal/life"
	"github.com/trash2bin/ai-character/internal/memory"
	"github.com/trash2bin/ai-character/internal/mood"
	"github.com/trash2bin/ai-character/internal/news"
	"github.com/trash2bin/ai-character/internal/pgstore"
	"github.com/trash2bin/ai-character/internal/tools"
)

// идентификатор единственного фронта демо: браузер.
const FrontID = "web"

const (
	gatewayName = "gateway"
	poolName    = "paid"
)

type Deps struct {
	Config config.Config
	Pool   *pgxpool.Pool
	Log    *slog.Logger
	// Client подменяет провайдера в тестах; nil означает сборку по конфигурации.
	Client llm.Client
}

type App struct {
	Service   *agent.Service
	Jobs      *jobs.Runner
	Chat      *chat.Service
	Store     *pgstore.Store
	Character *character.Composer
	Mood      *mood.Service
	News      *news.Collector
	// Compaction сводит длинные диалоги, Worker запускает её в фоне.
	Compaction       *compaction.Service
	CompactionWorker *compaction.Worker
	// Memory ищет по архиву и лору, MemoryWorker индексирует новые эпизоды,
	// MemoryAdmin отдаёт человеку его факты.
	Memory       *memory.Searcher
	MemoryWorker *memory.Worker
	MemoryAdmin  *memory.Service
	// Lore держит индекс мира в свежести после правок канона.
	Lore *memory.LoreRefresher
	// Life двигает время в приёмке: события, настроение и публикации идут тем же путём.
	Life *life.Engine
}

func New(deps Deps) (*App, error) {
	if deps.Pool == nil {
		return nil, fmt.Errorf("app: pool is required")
	}
	if deps.Log == nil {
		return nil, fmt.Errorf("app: logger is required")
	}
	storage := pgstore.New(deps.Pool, deps.Log, budgetOf(deps.Config), jobBudgetOf(deps.Config))
	metrics := meter.NewMemory()
	router, err := newRouter(deps, storage, metrics)
	if err != nil {
		return nil, err
	}
	// настроение двигает только тул модели и события жизни: других путей нет
	moodSettings := mood.Settings{
		HalfLife:         deps.Config.Mood.HalfLife,
		MaxDeltaPerTurn:  deps.Config.Mood.MaxDeltaPerTurn,
		JournalThreshold: deps.Config.Mood.JournalThreshold,
	}
	storage.SetMoodSettings(moodSettings)
	storage.SetCharacter(deps.Config.Character.ID)
	newsSettings := news.Settings{
		TTL:        deps.Config.News.TTL,
		Timeout:    deps.Config.News.Timeout,
		Window:     deps.Config.News.Window,
		Sources:    news.DefaultSettings().Sources,
		MaxItems:   deps.Config.News.MaxItems,
		RetryAfter: deps.Config.News.RetryAfter,
	}
	// таймзона живёт в профиле города: второго источника времени быть не должно
	cityProfile, err := storage.CityProfile(context.Background())
	if err != nil {
		return nil, err
	}
	location := lifeLocation(cityProfile, deps.Log)
	newsCollector := &news.Collector{
		Store:    storage,
		Fetcher:  news.NewFetcher(newsSettings.Timeout, newsSettings.MaxItems),
		Log:      deps.Log,
		Settings: newsSettings,
	}
	memoryEmbedder := memory.NewOpenAIEmbedder(deps.Config.Embedding.BaseURL, string(deps.Config.Embedding.APIKey),
		deps.Config.Embedding.Model, deps.Config.Embedding.Dims, deps.Config.Embedding.Timeout)
	memoryIndexer := &memory.Indexer{
		Store: storage, Embedder: memoryEmbedder, EpisodeSize: deps.Config.Memory.EpisodeMessages,
	}
	// лор переиндексируется после каждой правки канона: сигнал приходит из хранилища после коммита
	loreRefresher := memory.NewLoreRefresher(storage, memoryIndexer, deps.Config.Character.ID)
	loreRefresher.Log = deps.Log
	storage.SetLoreHook(loreRefresher.Notify)
	memoryWriter := &memory.Writer{Store: storage, CharacterID: deps.Config.Character.ID, Index: memoryIndexer, Log: deps.Log}
	memorySearcher := &memory.Searcher{
		Store: storage, Embedder: memoryEmbedder,
		DefaultLimit: deps.Config.Memory.SearchLimit, MinSimilarity: deps.Config.Memory.MinSimilarity,
	}
	builders := []tools.Builder{
		mood.NewTool(deps.Config.Character.ID, storage, moodSettings, deps.Config.Mood.MaxCallsPerSession),
		memory.NewWriteTool(memoryWriter, deps.Config.Memory.MaxCallsPerSession),
		memory.NewSearchTool(memorySearcher, deps.Config.Memory.MaxCallsPerSession),
		memory.NewLoreTool(memorySearcher, deps.Config.Memory.MaxCallsPerSession),
	}
	// новости читаются двумя тулами: сводка и одна новость, оба без похода в сеть
	builders = append(builders, news.NewTools(storage, news.ToolSettings{
		Window: newsSettings.Window, Location: location, Log: deps.Log,
	})...)
	factory := tools.NewFactory(builders...)
	service, err := agent.NewService(agent.Dependencies{
		LLM:           router,
		Tools:         func(ref core.SessionRef) agenttools.ToolProvider { return factory.Provider(ref) },
		Sessions:      storage,
		Plans:         storage,
		SessionSink:   storage,
		UsageSink:     storage,
		Conversations: storage,
		Guard:         agent.NilGuard{},
		Meter:         metrics,
		Logger:        deps.Log,
		Options:       agent.Options{DisableAskUser: true},
	})
	if err != nil {
		return nil, fmt.Errorf("app: assemble service: %w", err)
	}
	if err := service.RegisterFront(FrontID); err != nil {
		return nil, fmt.Errorf("app: register front: %w", err)
	}
	jobRegistry := jobs.NewRegistry()
	jobService, err := jobServiceOf(deps, storage, router, metrics, jobRegistry)
	if err != nil {
		return nil, err
	}
	// сводка это отдельный прогон со своим бюджетом турнов: лимит задания здесь не годится
	backgroundRegistry := jobs.NewRegistry()
	backgroundService, err := jobServiceOf(deps, storage, router, metrics, backgroundRegistry)
	if err != nil {
		return nil, err
	}
	summaryBudget := budgetFor(deps.Config, deps.Config.Compaction.MaxTurns, backgroundModel(deps.Config))
	storage.SetSummaryBudget(summaryBudget)
	composer := &character.Composer{
		Reader:     storage,
		Writer:     storage,
		Mood:       storage,
		Notes:      storage,
		NotesLimit: deps.Config.Compaction.MaxNotes,
		Log:        deps.Log,
		ID:         deps.Config.Character.ID,
		Limit:      deps.Config.Character.PromptBytes,
		Facts:      storage,
		FactsLimit: deps.Config.Memory.MaxFacts,
		Reactions:  storage,
		City:       storage,
	}
	moodService := &mood.Service{Store: storage, CharacterID: deps.Config.Character.ID, Settings: moodSettings}
	busySet := busy.New()
	runner := &jobs.Runner{Service: jobService, Front: FrontID, Registry: jobRegistry, Logger: deps.Log, Busy: busySet}
	compactionSettings := deps.Config.Compaction.Thresholds()
	compactionSettings.Model = backgroundModel(deps.Config)
	storage.SetCompactionSettings(compactionSettings)
	// фоновые прогоны не помечают диалог занятым: реплика ждёт сводку через Await, а генерация
	// идёт внутри подготовки хода
	backgroundRunner := &jobs.Runner{Service: backgroundService, Front: FrontID, Registry: backgroundRegistry, Logger: deps.Log}
	lifeEngine := &life.Engine{
		Mood:    moodService,
		CatchUp: life.NewService(storage, location, deps.Config.Life.MaxPublications, deps.Config.Life.MaxCatchUpSlots),
		Publisher: &life.Publisher{
			Store: storage,
		},
		Generator: &life.Generator{
			Store:       storage,
			Runner:      backgroundRunner,
			CharacterID: deps.Config.Character.ID,
			Quiet:       time.Duration(deps.Config.Life.QuietHours) * time.Hour,
			Timeout:     deps.Config.Life.GenerationTimeout,
			Location:    location,
			Log:         deps.Log,
		},
		Log: deps.Log,
	}
	compactor := &compaction.Service{
		Store:    storage,
		Runner:   backgroundRunner,
		Prompter: composer,
		Log:      deps.Log,
		Meter:    metrics,
		Indexer:  memoryIndexer,
		Busy:     busySet,
		Settings: compactionSettings,
	}
	compactionWorker := &compaction.Worker{Service: compactor, Log: deps.Log}
	memoryWorker := &memory.Worker{Store: storage, Indexer: memoryIndexer, Log: deps.Log}
	memoryAdmin := &memory.Service{Store: storage, Index: memoryIndexer, Log: deps.Log}
	turns := &chat.Service{
		Agent:       service,
		Store:       storage,
		Busy:        busySet,
		Log:         deps.Log,
		Front:       FrontID,
		Prompts:     composer,
		Life:        lifeEngine,
		News:        newsCollector,
		Compaction:  compactionWorker,
		Memory:      memoryWorker,
		Reactions:   storage,
		CharacterID: deps.Config.Character.ID,
		BufferSize:  chat.BufferSize,
		Retention:   chat.Retention,
		QueueTick:   deps.Config.Queue.Tick,
	}
	return &App{
		Service: service, Jobs: runner, Chat: turns, Store: storage,
		Character: composer, Mood: moodService, News: newsCollector,
		Compaction: compactor, CompactionWorker: compactionWorker,
		Memory: memorySearcher, MemoryWorker: memoryWorker, MemoryAdmin: memoryAdmin, Lore: loreRefresher,
		Life: lifeEngine,
	}, nil
}

// второй экземпляр сервиса ядра: у фоновых прогонов свои тулы и свой бюджет.
func jobServiceOf(deps Deps, storage *pgstore.Store, router *llm.Router, metrics meter.Meter, registry *jobs.Registry) (*agent.Service, error) {
	service, err := agent.NewService(agent.Dependencies{
		LLM:           router,
		Tools:         registry.Provider,
		Sessions:      storage,
		Plans:         storage,
		SessionSink:   storage,
		UsageSink:     storage,
		Conversations: storage,
		Guard:         agent.NilGuard{},
		Meter:         metrics,
		Logger:        deps.Log,
		Options:       agent.Options{DisableAskUser: true},
	})
	if err != nil {
		return nil, fmt.Errorf("app: assemble job service: %w", err)
	}
	if err := service.RegisterFront(FrontID); err != nil {
		return nil, fmt.Errorf("app: register job front: %w", err)
	}
	return service, nil
}

// время жизни и даты новостей считаются по городу персонажа: без профиля остаётся UTC.
func lifeLocation(profile city.Profile, log *slog.Logger) *time.Location {
	location, err := profile.Location()
	if err != nil {
		if log != nil {
			log.Warn("city timezone is not in the profile", "city", profile.Slug, "error", err)
		}
		return time.UTC
	}
	if profile.Empty() && log != nil {
		log.Warn("city is not seeded: life and news go by UTC, run make seed-city")
	}
	return location
}

func newRouter(deps Deps, storage *pgstore.Store, metrics meter.Meter) (*llm.Router, error) {
	client := deps.Client
	if client == nil {
		built, err := gatewayClient(deps.Config.LLM)
		if err != nil {
			return nil, fmt.Errorf("app: build llm client: %w", err)
		}
		client = built
	}
	router, err := llm.NewRouter(
		registryOf(deps.Config),
		map[string]llm.Client{gatewayName: client},
		storage,
		metrics,
		deps.Log,
	)
	if err != nil {
		return nil, fmt.Errorf("app: build router: %w", err)
	}
	return router, nil
}

// шлюз говорит на Responses API, поэтому адаптер ядровой: свой остаётся только
// транспорт, потому что таймаут заголовков это настройка приложения.
func gatewayClient(cfg config.LLM) (llm.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = cfg.Timeout
	// повторы делает роутер: скрытые повторы SDK прошли бы мимо его учёта и cooldown
	built := sdk.NewClient(
		option.WithAPIKey(cfg.APIKey.Value()),
		option.WithBaseURL(cfg.BaseURL),
		option.WithHTTPClient(&http.Client{Transport: transport}),
		option.WithMaxRetries(0),
	)
	return llmopenai.New(&built)
}

// реестр описывает единственную модель шлюза: уровень thinking объявляется усилием,
// потому что бюджет токенов адаптер не переводит.
func registryOf(cfg config.Config) llm.Registry {
	levels := []core.ThinkingLevel{
		core.ThinkingMinimal, core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh, core.ThinkingMax,
	}
	effort := map[core.ThinkingLevel]string{
		core.ThinkingMinimal: "minimal",
		core.ThinkingLow:     "low",
		core.ThinkingMedium:  "medium",
		core.ThinkingHigh:    "high",
		core.ThinkingMax:     "high",
	}
	return llm.Registry{
		Models: map[string]llm.ModelSpec{
			cfg.LLM.ChatModel: {
				ID:       cfg.LLM.ChatModel,
				Provider: gatewayName,
				Capabilities: llm.Capabilities{
					Streaming:      true,
					ToolCalling:    true,
					ThinkingLevels: levels,
					Thinking:       llm.ThinkingSpec{Effort: effort},
				},
				Pricing: llm.Pricing{
					InputPerMillion:     cfg.LLM.InputPerMillion,
					OutputPerMillion:    cfg.LLM.OutputPerMillion,
					ReasoningPerMillion: cfg.LLM.ReasoningPerMillion,
				},
			},
		},
		Providers: map[string]llm.ProviderSpec{
			gatewayName: {
				Name:          gatewayName,
				Pool:          poolName,
				Retries:       2,
				TimeoutMillis: cfg.LLM.Timeout.Milliseconds(),
			},
		},
	}
}

// бюджет одинаков для всех пользователей: тарифов в демо нет, значения из окружения.
func budgetOf(cfg config.Config) core.Budget {
	return budgetFor(cfg, cfg.Budget.MaxTurns, cfg.LLM.ChatModel)
}

// сводку пишет фоновая модель: она дешевле диалоговой и не участвует в разговоре.
func backgroundModel(cfg config.Config) string {
	if cfg.LLM.BackgroundModel != "" {
		return cfg.LLM.BackgroundModel
	}
	return cfg.LLM.ChatModel
}

// задание получает фоновую модель и малое число турнов: результат структурный.
func jobBudgetOf(cfg config.Config) core.Budget {
	return budgetFor(cfg, cfg.Jobs.MaxTurns, backgroundModel(cfg))
}

func budgetFor(cfg config.Config, turns int, model string) core.Budget {
	return core.Budget{
		MaxTurns:          turns,
		MaxCostUSD:        cfg.Budget.MaxCostUSD,
		MaxToolCalls:      cfg.Budget.MaxToolCalls,
		MaxDurationMillis: cfg.Budget.MaxDuration.Milliseconds(),
		Thinking:          core.ThinkingLevel(cfg.Budget.Thinking),
		Model:             model,
		Pool:              poolName,
	}
}
