// Адаптер эмбеддингов: провайдер задаётся настройками, поиск работает через один интерфейс.
package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"net/http"
	"strings"
	"time"
)

// Embedder переводит текст в вектор: модель и размерность обязаны совпадать с индексом.
type Embedder interface {
	ModelName() string
	Dimensions() int
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// OpenAIEmbedder говорит с /v1/embeddings любого совместимого провайдера.
type OpenAIEmbedder struct {
	BaseURL string
	APIKey  string
	Model   string
	Dims    int
	Client  *http.Client
}

// NewOpenAIEmbedder собирает адаптер из настроек: провайдер и модель задаются конфигурацией.
func NewOpenAIEmbedder(baseURL, apiKey, model string, dims int, timeout time.Duration) *OpenAIEmbedder {
	client := &http.Client{Timeout: timeout}
	if timeout <= 0 {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &OpenAIEmbedder{BaseURL: baseURL, APIKey: apiKey, Model: model, Dims: dims, Client: client}
}

func (e *OpenAIEmbedder) ModelName() string { return e.Model }

func (e *OpenAIEmbedder) Dimensions() int { return e.Dims }

type embeddingRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embeddingResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

func (e *OpenAIEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if e.Model == "" {
		return nil, errors.New("embedding model is not configured")
	}
	body, err := json.Marshal(embeddingRequest{Model: e.Model, Input: texts})
	if err != nil {
		return nil, fmt.Errorf("encode embedding request: %w", err)
	}
	url := strings.TrimSuffix(e.BaseURL, "/") + "/embeddings"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build embedding request: %w", err)
	}
	request.Header.Set("content-type", "application/json")
	if e.APIKey != "" {
		request.Header.Set("authorization", "Bearer "+e.APIKey)
	}
	client := e.Client
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("embedding request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embedding provider answered %s", response.Status)
	}
	var parsed embeddingResponse
	if err := json.NewDecoder(response.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode embedding response: %w", err)
	}
	if len(parsed.Data) != len(texts) {
		return nil, fmt.Errorf("embedding provider returned %d vectors for %d texts", len(parsed.Data), len(texts))
	}
	// порядок ответа не гарантирован: индекс приходит вместе с вектором
	vectors := make([][]float32, len(texts))
	for _, item := range parsed.Data {
		if item.Index < 0 || item.Index >= len(vectors) {
			return nil, fmt.Errorf("embedding provider returned index %d", item.Index)
		}
		if e.Dims > 0 && len(item.Embedding) != e.Dims {
			return nil, fmt.Errorf("model %q returns %d dimensions, EMBEDDING_DIMS is %d: pick a model of the same size or migrate the vector column",
				e.Model, len(item.Embedding), e.Dims)
		}
		vectors[item.Index] = item.Embedding
	}
	for index, vector := range vectors {
		if vector == nil {
			return nil, fmt.Errorf("embedding provider skipped text %d", index)
		}
	}
	return vectors, nil
}

// FakeEmbedder считает вектор из слов: похожие тексты оказываются рядом, провайдер не нужен.
type FakeEmbedder struct {
	Name  string
	Width int
}

func (f *FakeEmbedder) ModelName() string { return f.Name }

func (f *FakeEmbedder) Dimensions() int { return f.Width }

func (f *FakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	vectors := make([][]float32, len(texts))
	for index, text := range texts {
		vectors[index] = f.vector(text)
	}
	return vectors, nil
}

func (f *FakeEmbedder) vector(text string) []float32 {
	vector := make([]float32, f.Width)
	for _, word := range strings.Fields(strings.ToLower(text)) {
		word = strings.Trim(word, ".,!?;:()«»\"")
		if word == "" {
			continue
		}
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(word))
		vector[int(hash.Sum32())%f.Width]++
	}
	var norm float64
	for _, value := range vector {
		norm += float64(value) * float64(value)
	}
	if norm == 0 {
		vector[0] = 1
		return vector
	}
	norm = math.Sqrt(norm)
	for index := range vector {
		vector[index] = float32(float64(vector[index]) / norm)
	}
	return vector
}
