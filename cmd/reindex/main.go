// Переиндексация лора: профиль, друзья, места и события жизни попадают в поиск по миру.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/trash2bin/agentygo/core"

	"github.com/trash2bin/ai-character/internal/config"
	"github.com/trash2bin/ai-character/internal/memory"
	"github.com/trash2bin/ai-character/internal/pgstore"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "reindex:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	probe := flag.Bool("probe", false, "показать, какие модели эмбеддингов отдаёт провайдер")
	query := flag.String("query", "", "проверить поиск по архиву указанного человека")
	userID := flag.String("user", "", "идентификатор человека для проверки поиска")
	flag.Parse()

	cfg, err := config.Load(config.FromEnv())
	if err != nil {
		return err
	}
	if *probe {
		return probeModels(ctx, cfg.Embedding)
	}
	if cfg.Embedding.Model == "" {
		return errors.New("EMBEDDING_MODEL is not set: the lore index would stay empty")
	}
	db, err := config.LoadDB(config.FromEnv())
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, string(db.DSN))
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer pool.Close()
	store := pgstore.New(pool, slog.Default(), core.Budget{}, core.Budget{})

	indexer := &memory.Indexer{
		Store: store,
		Embedder: memory.NewOpenAIEmbedder(cfg.Embedding.BaseURL, string(cfg.Embedding.APIKey),
			cfg.Embedding.Model, cfg.Embedding.Dims, cfg.Embedding.Timeout),
	}
	if *query != "" {
		return probeSearch(ctx, cfg, store, indexer, *query, *userID)
	}
	documents, err := store.LoreDocuments(ctx, cfg.Character.ID)
	if err != nil {
		return err
	}
	started := time.Now()
	written, err := indexer.ReindexLore(ctx, documents)
	if err != nil {
		return err
	}
	slog.Info("lore is reindexed", "documents", len(documents), "written", written, "took", time.Since(started))
	return nil
}

// probeSearch показывает, что вернул бы поиск: порог и близость видно на живых данных.
func probeSearch(ctx context.Context, cfg config.Config, store *pgstore.Store, indexer *memory.Indexer, query, userID string) error {
	searcher := &memory.Searcher{
		Store: store, Embedder: indexer.Embedder,
		DefaultLimit: cfg.Memory.SearchLimit, MinSimilarity: cfg.Memory.MinSimilarity,
	}
	searches := []struct {
		scope string
		kinds []memory.Kind
	}{
		{userID, []memory.Kind{memory.KindEpisode, memory.KindSummary, memory.KindFact}},
		{"", []memory.Kind{memory.KindLore}},
	}
	for _, search := range searches {
		hits, err := searcher.Search(ctx, search.scope, search.kinds, query, cfg.Memory.SearchLimit)
		if err != nil {
			return err
		}
		fmt.Printf("%v: %d записей\n", search.kinds, len(hits))
		for _, hit := range hits {
			text := strings.ReplaceAll(hit.Text, "\n", " ")
			if len(text) > 60 {
				text = text[:60]
			}
			fmt.Printf("  %.3f %s %s %s\n", hit.Score, hit.Kind, hit.RefID, text)
		}
	}
	return nil
}

// probeModels печатает модели провайдера и размерность эмбеддингов: выбор модели для стенда.
func probeModels(ctx context.Context, settings config.Embedding) error {
	client := &http.Client{Timeout: settings.Timeout}
	base := strings.TrimSuffix(settings.BaseURL, "/")
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return err
	}
	if settings.APIKey != "" {
		request.Header.Set("authorization", "Bearer "+string(settings.APIKey))
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	var listed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&listed); err != nil {
		return fmt.Errorf("decode model list: %w", err)
	}
	candidates := make([]string, 0, len(listed.Data))
	for _, model := range listed.Data {
		if strings.Contains(strings.ToLower(model.ID), "embed") {
			candidates = append(candidates, model.ID)
		}
	}
	if settings.Model != "" {
		candidates = append(candidates, settings.Model)
	}
	if len(candidates) == 0 {
		fmt.Println("провайдер не назвал ни одной модели эмбеддингов")
		return nil
	}
	// размерность нужна для колонки vector: без неё индекс не построить
	for _, model := range candidates {
		embedder := memory.NewOpenAIEmbedder(base, string(settings.APIKey), model, 0, settings.Timeout)
		vectors, err := embedder.Embed(ctx, []string{"проверка"})
		if err != nil {
			fmt.Printf("%-40s ошибка: %v\n", model, err)
			continue
		}
		fmt.Printf("%-40s размерность %d\n", model, len(vectors[0]))
	}
	return nil
}
