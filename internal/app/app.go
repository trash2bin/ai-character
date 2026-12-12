// Сборка сервиса ядра в одной точке: конфиг, пул, хранилище, роутер моделей, тулы и фронт.
package app

import (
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
	"github.com/trash2bin/ai-character/internal/compaction"
	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/jobs"
	"github.com/trash2bin/ai-character/internal/life"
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
		Limit:      deps.Config.News.Limit,
		Sources:    news.DefaultSettings().Sources,
		MaxItems:   deps.Config.News.MaxItems,
		Candidates: deps.Config.News.Candidates,
		RetryAfter: deps.Config.News.RetryAfter,
	}
	newsCollector := &news.Collector{
		Store:    storage,
		Fetcher:  news.NewFetcher(newsSettings.Timeout, newsSettings.MaxItems),
		Log:      deps.Log,
		Settings: newsSettings,
	}
	factory := tools.NewFactory(
		mood.NewTool(deps.Config.Character.ID, storage, moodSettings, deps.Config.Mood.MaxCallsPerSession),
		news.NewTool(storage, newsSettings.Window),
	)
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
	summaryRegistry := jobs.NewRegistry()
	summaryService, err := jobServiceOf(deps, storage, router, metrics, summaryRegistry)
	if err != nil {
		return nil, err
	}
	summaryBudget := budgetFor(deps.Config, deps.Config.Compaction.MaxTurns, backgroundModel(deps.Config))
	storage.SetSummaryBudget(summaryBudget)
	composer := &character.Composer{
		Reader:     storage,
		Writer:     storage,
		Mood:       storage,
		News:       newsCollector,
		Notes:      storage,
		NotesLimit: deps.Config.Compaction.MaxNotes,
		Log:        deps.Log,
		ID:         deps.Config.Character.ID,
		Limit:      deps.Config.Character.PromptBytes,
	}
	moodService := &mood.Service{Store: storage, CharacterID: deps.Config.Character.ID, Settings: moodSettings}
	lifeEngine := &life.Engine{
		Mood:    moodService,
		CatchUp: life.NewService(storage, lifeLocation(deps.Config.Life.Timezone), deps.Config.Life.MaxPublications, deps.Config.Life.MaxCatchUpSlots),
		Publisher: &life.Publisher{
			Store: storage,
		},
		Log: deps.Log,
	}
	busySet := busy.New()
	runner := &jobs.Runner{Service: jobService, Front: FrontID, Registry: jobRegistry, Logger: deps.Log, Busy: busySet}
	compactionSettings := deps.Config.Compaction.Thresholds()
	compactionSettings.Model = backgroundModel(deps.Config)
	storage.SetCompactionSettings(compactionSettings)
	// прогон сводки не помечает диалог занятым: реплика ждёт его через Await, а не получает отказ
	summaryRunner := &jobs.Runner{Service: summaryService, Front: FrontID, Registry: summaryRegistry, Logger: deps.Log}
	compactor := &compaction.Service{
		Store:    storage,
		Runner:   summaryRunner,
		Prompter: composer,
		Log:      deps.Log,
		Meter:    metrics,
		Busy:     busySet,
		Settings: compactionSettings,
	}
	compactionWorker := &compaction.Worker{Service: compactor, Log: deps.Log}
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
		CharacterID: deps.Config.Character.ID,
		BufferSize:  chat.BufferSize,
		Retention:   chat.Retention,
		QueueTick:   deps.Config.Queue.Tick,
	}
	return &App{
		Service: service, Jobs: runner, Chat: turns, Store: storage,
		Character: composer, Mood: moodService, News: newsCollector,
		Compaction: compactor, CompactionWorker: compactionWorker,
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

// неизвестная зона уже отсеяна конфигурацией, здесь достаточно UTC как запасного варианта.
func lifeLocation(name string) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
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
