// Индексация: эпизоды диалога и лор мира, инкрементально и с проверкой источника.
package memory

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Message это реплика диалога в том виде, в каком она идёт в индекс.
type Message struct {
	Seq  int64
	Role string
	Text string
}

// Episode это готовый кусок диалога: ссылка включает границы, поэтому повтор не плодит записей.
type Episode struct {
	RefID string
	Text  string
	From  int64
	To    int64
}

// Document это единица лора: профиль, друг, место или событие жизни.
type Document struct {
	RefID string
	Text  string
}

// Episodes режет диалог на куски с перекрытием в одну реплику и не индексирует хвост.
func Episodes(conversationID string, messages []Message, size int) []Episode {
	if size <= 1 {
		size = 2
	}
	stride := size - 1
	episodes := make([]Episode, 0, len(messages)/stride)
	for start := 0; start+size <= len(messages); start += stride {
		chunk := messages[start : start+size]
		text := transcript(chunk)
		if text == "" {
			continue
		}
		from, to := chunk[0].Seq, chunk[len(chunk)-1].Seq
		episodes = append(episodes, Episode{
			RefID: conversationID + ":" + strconv.FormatInt(from, 10) + "-" + strconv.FormatInt(to, 10),
			Text:  text,
			From:  from,
			To:    to,
		})
	}
	return episodes
}

// результаты инструментов шумят: в индекс идёт только то, что сказали люди
func transcript(chunk []Message) string {
	var text strings.Builder
	for _, message := range chunk {
		if message.Role != "user" && message.Role != "assistant" {
			continue
		}
		body := strings.TrimSpace(message.Text)
		if body == "" {
			continue
		}
		if text.Len() > 0 {
			text.WriteString("\n")
		}
		text.WriteString(body)
	}
	return text.String()
}

// IndexStore это запись индекса: без проверки источника повторный запуск дублирует записи.
type IndexStore interface {
	IndexRecordMatches(ctx context.Context, kind Kind, refID, model, text string) (bool, error)
	UpsertIndexRecord(ctx context.Context, record Record) error
	DeactivateIndexRecord(ctx context.Context, kind Kind, refID, model string) error
	ListIndexRefs(ctx context.Context, kind Kind, model string) ([]string, error)
	EpisodeRefs(ctx context.Context, conversationID, model string) ([]string, error)
	DeactivateIndexByPrefix(ctx context.Context, kind Kind, prefix, keep string) error
	ConversationOwner(ctx context.Context, conversationID string) (string, error)
}

// Indexer пишет в индекс новые эпизоды и обновляет лор.
type Indexer struct {
	Store       IndexStore
	Embedder    Embedder
	EpisodeSize int
}

// IndexEpisodes индексирует полные куски диалога: хвост подождёт следующей реплики.
func (i *Indexer) IndexEpisodes(ctx context.Context, userID, conversationID string, messages []Message) (int, error) {
	if i.Embedder == nil || i.Embedder.ModelName() == "" {
		return 0, ErrSearchDisabled
	}
	episodes := Episodes(conversationID, messages, i.EpisodeSize)
	known, err := i.Store.EpisodeRefs(ctx, conversationID, i.Embedder.ModelName())
	if err != nil {
		return 0, err
	}
	// готовые куски не переписываются: новые появляются только в конце диалога
	indexed := make(map[string]bool, len(known))
	for _, ref := range known {
		indexed[ref] = true
	}
	written := 0
	for _, episode := range episodes {
		if indexed[episode.RefID] {
			continue
		}
		if err := i.index(ctx, KindEpisode, episode.RefID, userID, episode.Text); err != nil {
			return written, err
		}
		written++
	}
	return written, nil
}

// IndexFact пишет факт в индекс: без этого поиск не находит запомненное.
func (i *Indexer) IndexFact(ctx context.Context, userID string, factID int64, text string) error {
	if i.Embedder == nil || i.Embedder.ModelName() == "" {
		return ErrSearchDisabled
	}
	return i.index(ctx, KindFact, strconv.FormatInt(factID, 10), userID, text)
}

// IndexSummary кладёт сводку в архив и гасит прошлую сводку того же диалога.
func (i *Indexer) IndexSummary(ctx context.Context, conversationID string, summaryID int64, text string) error {
	if i.Embedder == nil || i.Embedder.ModelName() == "" {
		return ErrSearchDisabled
	}
	if strings.TrimSpace(text) == "" {
		return nil
	}
	// сводка принадлежит человеку: с пустым владельцем личный поиск её никогда не найдёт
	owner, err := i.Store.ConversationOwner(ctx, conversationID)
	if err != nil {
		return fmt.Errorf("summary owner: %w", err)
	}
	ref := conversationID + ":" + strconv.FormatInt(summaryID, 10)
	if err := i.index(ctx, KindSummary, ref, owner, text); err != nil {
		return err
	}
	return i.Store.DeactivateIndexByPrefix(ctx, KindSummary, conversationID+":", ref)
}

// DeactivateSummary гасит сводки диалога: откат сжатия не должен оставлять их в поиске.
func (i *Indexer) DeactivateSummary(ctx context.Context, conversationID string) error {
	if i.Embedder == nil || i.Embedder.ModelName() == "" {
		return ErrSearchDisabled
	}
	return i.Store.DeactivateIndexByPrefix(ctx, KindSummary, conversationID+":", "")
}

// ReindexLore переиндексирует лор и гасит записи, у которых источника больше нет.
func (i *Indexer) ReindexLore(ctx context.Context, documents []Document) (int, error) {
	if i.Embedder == nil || i.Embedder.ModelName() == "" {
		return 0, ErrSearchDisabled
	}
	model := i.Embedder.ModelName()
	written := 0
	alive := make(map[string]bool, len(documents))
	changed := make([]Document, 0, len(documents))
	for _, document := range documents {
		alive[document.RefID] = true
		matches, err := i.Store.IndexRecordMatches(ctx, KindLore, document.RefID, model, document.Text)
		if err != nil {
			return written, err
		}
		if matches {
			continue
		}
		changed = append(changed, document)
	}
	// изменённые документы считаются одной пачкой: провайдер принимает список текстов
	for start := 0; start < len(changed); start += loreBatch {
		end := min(start+loreBatch, len(changed))
		if err := i.indexBatch(ctx, KindLore, "", changed[start:end]); err != nil {
			return written, err
		}
		written += end - start
	}
	// событие могли выключить или удалить: его запись не должна оставаться активной
	refs, err := i.Store.ListIndexRefs(ctx, KindLore, model)
	if err != nil {
		return written, err
	}
	for _, ref := range refs {
		if alive[ref] {
			continue
		}
		if err := i.Store.DeactivateIndexRecord(ctx, KindLore, ref, model); err != nil {
			return written, err
		}
	}
	return written, nil
}

func (i *Indexer) index(ctx context.Context, kind Kind, refID, userID, text string) error {
	return i.indexBatch(ctx, kind, userID, []Document{{RefID: refID, Text: text}})
}

// indexBatch считает векторы одной пачкой и пишет записи по порядку документов.
func (i *Indexer) indexBatch(ctx context.Context, kind Kind, userID string, documents []Document) error {
	if len(documents) == 0 {
		return nil
	}
	texts := make([]string, 0, len(documents))
	for _, document := range documents {
		texts = append(texts, document.Text)
	}
	vectors, err := i.Embedder.Embed(ctx, texts)
	if err != nil {
		return fmt.Errorf("embed %s %s: %w", kind, documents[0].RefID, err)
	}
	if len(vectors) != len(documents) {
		return fmt.Errorf("embed %s %s: %d vectors for %d texts", kind, documents[0].RefID, len(vectors), len(documents))
	}
	for index, document := range documents {
		if err := i.Store.UpsertIndexRecord(ctx, Record{
			Kind: kind, RefID: document.RefID, UserID: userID, Text: document.Text,
			Embedding: vectors[index], Model: i.Embedder.ModelName(), Dims: i.Embedder.Dimensions(),
		}); err != nil {
			return err
		}
	}
	return nil
}
