// Сборка сервиса ядра в одной точке: конфиг, пул, хранилище, роутер моделей, тулы и фронт.
package app

import (
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/trash2bin/agentygo/agent"
	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"
	"github.com/trash2bin/agentygo/meter"
	agenttools "github.com/trash2bin/agentygo/tools"

	"github.com/trash2bin/ai-character/internal/busy"
	"github.com/trash2bin/ai-character/internal/character"
	"github.com/trash2bin/ai-character/internal/chat"
	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/jobs"
	"github.com/trash2bin/ai-character/internal/llmclient"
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
	factory := tools.NewFactory()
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
	jobService, err := agent.NewService(agent.Dependencies{
		LLM:           router,
		Tools:         jobRegistry.Provider,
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
	if err := jobService.RegisterFront(FrontID); err != nil {
		return nil, fmt.Errorf("app: register job front: %w", err)
	}
	composer := &character.Composer{
		Reader: storage,
		Writer: storage,
		ID:     deps.Config.Character.ID,
		Limit:  deps.Config.Character.PromptBytes,
	}
	busySet := busy.New()
	runner := &jobs.Runner{Service: jobService, Front: FrontID, Registry: jobRegistry, Logger: deps.Log, Busy: busySet}
	turns := &chat.Service{
		Agent:       service,
		Store:       storage,
		Busy:        busySet,
		Log:         deps.Log,
		Front:       FrontID,
		Prompts:     composer,
		CharacterID: deps.Config.Character.ID,
		BufferSize:  chat.BufferSize,
		Retention:   chat.Retention,
	}
	return &App{Service: service, Jobs: runner, Chat: turns, Store: storage, Character: composer}, nil
}

func newRouter(deps Deps, storage *pgstore.Store, metrics meter.Meter) (*llm.Router, error) {
	client := deps.Client
	if client == nil {
		built, err := llmclient.New(llmclient.Config{
			BaseURL:       deps.Config.LLM.BaseURL,
			APIKey:        deps.Config.LLM.APIKey.Value(),
			HeaderTimeout: deps.Config.LLM.Timeout,
			Logger:        deps.Log,
		})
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
					InputPerMillion:  cfg.LLM.InputPerMillion,
					OutputPerMillion: cfg.LLM.OutputPerMillion,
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

// задание получает фоновую модель и малое число турнов: результат структурный.
func jobBudgetOf(cfg config.Config) core.Budget {
	return budgetFor(cfg, cfg.Jobs.MaxTurns, cfg.LLM.BackgroundModel)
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
