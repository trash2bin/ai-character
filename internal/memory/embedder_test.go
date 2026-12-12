// Тесты адаптера эмбеддингов: разбор ответа, порядок векторов и отказ провайдера.
package memory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOpenAIEmbedderKeepsTheProviderOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("authorization"); got != "Bearer key-1" {
			t.Errorf("authorization = %q", got)
		}
		var request embeddingRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if request.Model != "embed-small" || len(request.Input) != 2 {
			t.Errorf("request = %+v", request)
		}
		// ответ приходит в обратном порядке: приложение обязано расставить векторы по индексу
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"index": 1, "embedding": []float32{0, 1, 0}},
			{"index": 0, "embedding": []float32{1, 0, 0}},
		}})
	}))
	defer server.Close()

	embedder := &OpenAIEmbedder{
		BaseURL: server.URL + "/v1/", APIKey: "key-1", Model: "embed-small", Dims: 3,
		Client: &http.Client{Timeout: 5 * time.Second},
	}
	vectors, err := embedder.Embed(context.Background(), []string{"первый", "второй"})
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if len(vectors) != 2 || vectors[0][0] != 1 || vectors[1][1] != 1 {
		t.Fatalf("vectors = %v", vectors)
	}
}

func TestOpenAIEmbedderRejectsOtherDimensions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"index": 0, "embedding": []float32{1, 0}},
		}})
	}))
	defer server.Close()

	embedder := &OpenAIEmbedder{BaseURL: server.URL, Model: "embed-small", Dims: 3, Client: server.Client()}
	if _, err := embedder.Embed(context.Background(), []string{"текст"}); err == nil {
		t.Fatal("vector of another dimension is accepted")
	}
}

func TestOpenAIEmbedderReportsProviderFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	embedder := &OpenAIEmbedder{BaseURL: server.URL, Model: "embed-small", Dims: 2, Client: server.Client()}
	if _, err := embedder.Embed(context.Background(), []string{"текст"}); err == nil {
		t.Fatal("failed provider is reported as success")
	}
}

func TestOpenAIEmbedderWithoutModelDoesNothing(t *testing.T) {
	embedder := &OpenAIEmbedder{}
	vectors, err := embedder.Embed(context.Background(), nil)
	if err != nil || vectors != nil {
		t.Fatalf("empty input = %v, %v", vectors, err)
	}
	if _, err := embedder.Embed(context.Background(), []string{"текст"}); err == nil {
		t.Fatal("embedding without a model is accepted")
	}
}

// фейковый провайдер ставит похожие тексты рядом: на нём проверяется поиск
func TestFakeEmbedderKeepsSimilarTextsClose(t *testing.T) {
	embedder := &FakeEmbedder{Name: "fake", Width: 64}
	vectors, err := embedder.Embed(context.Background(), []string{"люблю кофе по утрам", "кофе по утрам", "трамвай сломался"})
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	near := cosine(vectors[0], vectors[1])
	far := cosine(vectors[0], vectors[2])
	if near <= far {
		t.Fatalf("similarity of similar texts %v is not above the unrelated one %v", near, far)
	}
}

func cosine(left, right []float32) float64 {
	var sum float64
	for index := range left {
		sum += float64(left[index]) * float64(right[index])
	}
	return sum
}
