// Тесты конфигурации: умолчания, перечень отсутствующих ключей, отказ на мусоре, маска секретов.
// Работают на подставном Lookup, внешних сервисов не требуют.
package config

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func lookupFrom(pairs map[string]string) Lookup {
	return func(key string) (string, bool) {
		v, ok := pairs[key]
		return v, ok
	}
}

func valid() map[string]string {
	return map[string]string{
		"DATABASE_URL":   "postgres://app:app@localhost:5433/app?sslmode=disable",
		"AUTH_SIGN_KEY":  strings.Repeat("k", 32),
		"LLM_BASE_URL":   "https://api.example.com/v1",
		"LLM_API_KEY":    "sk-secret-value",
		"LLM_CHAT_MODEL": "chat-model",
	}
}

func TestLoadAppliesDefaults(t *testing.T) {
	cfg, err := Load(lookupFrom(valid()))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTP.Addr != ":8080" {
		t.Fatalf("addr = %q", cfg.HTTP.Addr)
	}
	if cfg.Admin {
		t.Fatalf("admin mode on by default")
	}
	if cfg.LLM.BackgroundModel != "chat-model" {
		t.Fatalf("background model = %q", cfg.LLM.BackgroundModel)
	}
	if cfg.Compaction.HardTokens != 40000 || cfg.Compaction.SoftTokens != 30000 {
		t.Fatalf("thresholds = %d/%d", cfg.Compaction.HardTokens, cfg.Compaction.SoftTokens)
	}
	if cfg.Compaction.IdleBeforeSoft != 30*time.Minute {
		t.Fatalf("idle = %s", cfg.Compaction.IdleBeforeSoft)
	}
	if cfg.HTTP.BodyLimit != 64<<10 {
		t.Fatalf("body limit = %d", cfg.HTTP.BodyLimit)
	}
	if cfg.Life.Timezone != "Europe/Moscow" || cfg.Life.MaxPublications != 3 {
		t.Fatalf("life = %+v", cfg.Life)
	}
	if cfg.News.TTL != 30*time.Minute || cfg.News.Limit != 5 || cfg.News.Window != 72*time.Hour {
		t.Fatalf("news = %+v", cfg.News)
	}
}

// пороги связаны: несогласованные значения не должны доехать до запуска
func TestCompactionThresholdsMustAgree(t *testing.T) {
	load := func(overrides map[string]string) (Config, error) {
		values := valid()
		for key, value := range overrides {
			values[key] = value
		}
		return Load(lookupFrom(values))
	}
	if _, err := load(nil); err != nil {
		t.Fatalf("defaults are rejected: %v", err)
	}
	// хвост больше половины мягкого порога: после сжатия контекст снова перевалит порог
	if _, err := load(map[string]string{"COMPACTION_TAIL_TOKENS": "20000", "COMPACTION_SOFT_TOKENS": "30000"}); err == nil {
		t.Fatal("tail budget above half of soft threshold is accepted")
	}
	// жёсткий порог ниже мягкого с хвостом: сжатие не сможет уложиться в бюджет
	if _, err := load(map[string]string{"COMPACTION_HARD_TOKENS": "35000", "COMPACTION_TAIL_TOKENS": "12000", "COMPACTION_SOFT_TOKENS": "30000"}); err == nil {
		t.Fatal("hard threshold below soft plus tail is accepted")
	}
}

func TestNewsSettingsAreValidated(t *testing.T) {
	env := valid()
	env["NEWS_LIMIT"] = "0"
	if _, err := Load(lookupFrom(env)); err == nil {
		t.Fatal("zero news limit passed validation")
	}
	env["NEWS_LIMIT"] = "5"
	env["NEWS_TTL"] = "0s"
	if _, err := Load(lookupFrom(env)); err == nil {
		t.Fatal("zero news ttl passed validation")
	}
}

func TestAdminModeComesFromFlag(t *testing.T) {
	env := valid()
	env["ADMIN_MODE"] = "true"
	cfg, err := Load(lookupFrom(env))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.Admin {
		t.Fatalf("admin mode is off")
	}

	env["ADMIN_MODE"] = "yes please"
	if _, err := Load(lookupFrom(env)); err == nil {
		t.Fatalf("garbage accepted")
	}
}

func TestLoadReportsEveryMissingKey(t *testing.T) {
	_, err := Load(lookupFrom(map[string]string{}))
	if err == nil {
		t.Fatal("want error")
	}
	for _, key := range []string{"DATABASE_URL", "AUTH_SIGN_KEY", "LLM_BASE_URL", "LLM_API_KEY", "LLM_CHAT_MODEL"} {
		if !strings.Contains(err.Error(), key) {
			t.Fatalf("error %q does not mention %s", err, key)
		}
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	cases := map[string]map[string]string{
		"short sign key":    {"AUTH_SIGN_KEY": "short"},
		"bad integer":       {"DB_MAX_CONNS": "many"},
		"bad duration":      {"LLM_TIMEOUT": "soon"},
		"relative base url": {"LLM_BASE_URL": "api.example.com"},
		"soft above hard":   {"COMPACTION_SOFT_TOKENS": "50000"},
		"min above max":     {"DB_MIN_CONNS": "16"},
		"unknown timezone":  {"LIFE_TIMEZONE": "Mars/Olympus"},
		"zero publications": {"LIFE_MAX_PUBLICATIONS": "0"},
		"catch up forever":  {"LIFE_MAX_CATCHUP_SLOTS": "9000"},
	}
	for name, patch := range cases {
		t.Run(name, func(t *testing.T) {
			env := valid()
			for k, v := range patch {
				env[k] = v
			}
			if _, err := Load(lookupFrom(env)); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestLoadDBRequiresOnlyDatabaseSettings(t *testing.T) {
	cfg, err := LoadDB(lookupFrom(map[string]string{
		"DATABASE_URL": "postgres://app:app@localhost:5439/app?sslmode=disable",
	}))
	if err != nil {
		t.Fatalf("load db: %v", err)
	}
	if cfg.MaxConns != 8 || cfg.MinConns != 1 {
		t.Fatalf("pool = %d/%d", cfg.MaxConns, cfg.MinConns)
	}

	if _, err := LoadDB(lookupFrom(map[string]string{})); err == nil {
		t.Fatal("want error for missing DATABASE_URL")
	} else if !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("error %q does not mention DATABASE_URL", err)
	}
}

func TestSecretsAreMasked(t *testing.T) {
	cfg, err := Load(lookupFrom(valid()))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, leaked := range []string{"sk-secret-value", strings.Repeat("k", 32), "app:app@localhost"} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("json contains secret: %s", raw)
		}
	}
	if strings.Contains(fmt.Sprintf("%v", cfg), "sk-secret-value") {
		t.Fatal("formatted config contains secret")
	}
	if cfg.LLM.APIKey.Value() != "sk-secret-value" {
		t.Fatal("value accessor must return the real secret")
	}
}

// интервал обхода очереди читается из окружения: от него зависит, как быстро ответят на реплику
func TestLoadReadsQueueTick(t *testing.T) {
	pairs := valid()
	pairs["QUEUE_TICK"] = "15s"
	cfg, err := Load(lookupFrom(pairs))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Queue.Tick != 15*time.Second {
		t.Fatalf("queue tick = %v, want 15s", cfg.Queue.Tick)
	}

	cfg, err = Load(lookupFrom(valid()))
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	if cfg.Queue.Tick != 5*time.Second {
		t.Fatalf("default queue tick = %v, want 5s", cfg.Queue.Tick)
	}
}

// цена reasoning читается отдельно: при нуле токены размышлений считаются бесплатными
func TestLoadReadsReasoningPrice(t *testing.T) {
	pairs := valid()
	pairs["LLM_REASONING_PER_MILLION"] = "0.28"
	cfg, err := Load(lookupFrom(pairs))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.LLM.ReasoningPerMillion != 0.28 {
		t.Fatalf("reasoning price = %v, want 0.28", cfg.LLM.ReasoningPerMillion)
	}

	pairs["LLM_REASONING_PER_MILLION"] = "-1"
	if _, err := Load(lookupFrom(pairs)); err == nil {
		t.Fatal("negative reasoning price is accepted")
	}
}

func TestLoadReadsGenerationTimeout(t *testing.T) {
	pairs := valid()
	pairs["LIFE_GENERATION_TIMEOUT"] = "7s"
	cfg, err := Load(lookupFrom(pairs))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Life.GenerationTimeout != 7*time.Second {
		t.Fatalf("generation timeout = %v, want 7s", cfg.Life.GenerationTimeout)
	}

	pairs["LIFE_GENERATION_TIMEOUT"] = "0s"
	if _, err := Load(lookupFrom(pairs)); err == nil {
		t.Fatal("zero generation timeout is accepted")
	}
}

// ноль часов тишины это выключатель генерации, а не ошибка настройки
func TestLoadAcceptsZeroQuietHours(t *testing.T) {
	pairs := valid()
	pairs["LIFE_QUIET_HOURS"] = "0"
	cfg, err := Load(lookupFrom(pairs))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Life.QuietHours != 0 {
		t.Fatalf("quiet hours = %d, want zero", cfg.Life.QuietHours)
	}

	pairs["LIFE_QUIET_HOURS"] = "-1"
	if _, err := Load(lookupFrom(pairs)); err == nil {
		t.Fatal("negative quiet hours are accepted")
	}
}
