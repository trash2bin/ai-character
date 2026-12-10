// Адаптер Chat Completions под контракт llm.Client: шлюз говорит на этом диалекте,
// ядро ждёт свой. Вся разница диалектов живёт здесь, доменный код её не видит.
package llmclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/trash2bin/agentygo/llm"
)

type Config struct {
	BaseURL string
	APIKey  string
	// Timeout ограничивает ожидание заголовков ответа, а не весь поток: генерация
	// длинного ответа дольше таймаута не обрывается.
	Timeout    time.Duration
	HTTPClient *http.Client
}

type Client struct {
	endpoint string
	apiKey   string
	http     *http.Client
}

var _ llm.Client = (*Client)(nil)

func New(cfg Config) (*Client, error) {
	endpoint, err := chatEndpoint(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("llm client: API key is required")
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: cfg.Timeout}}
	}
	return &Client{endpoint: endpoint, apiKey: cfg.APIKey, http: client}, nil
}

// chatEndpoint принимает и базу, и полный путь: у шлюзов он бывает с префиксом.
func chatEndpoint(base string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return "", fmt.Errorf("llm client: base url: %w", err)
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("llm client: base url %q is not absolute", base)
	}
	path := strings.TrimSuffix(parsed.Path, "/")
	if !strings.HasSuffix(path, "/chat/completions") {
		path += "/chat/completions"
	}
	parsed.Path = path
	return parsed.String(), nil
}

func (c *Client) Stream(ctx context.Context, request llm.Request, emit func(llm.StreamEvent) error) (llm.Response, error) {
	body, err := encodeRequest(request)
	if err != nil {
		return llm.Response{}, err
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return llm.Response{}, fmt.Errorf("llm client: build request: %w", err)
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "text/event-stream")
	httpRequest.Header.Set("Authorization", "Bearer "+c.apiKey)
	response, err := c.http.Do(httpRequest)
	if err != nil {
		return llm.Response{}, fmt.Errorf("llm client: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return llm.Response{}, responseError(response)
	}
	return decodeStream(response.Body, emit)
}

// responseError несёт тело ответа целиком: провайдеры кладут причину в него, а не в заголовки.
func responseError(response *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	message := strings.TrimSpace(string(raw))
	var envelope struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err == nil && envelope.Error.Message != "" {
		message = envelope.Error.Message
	}
	if message == "" {
		message = http.StatusText(response.StatusCode)
	}
	failure := fmt.Errorf("llm client: provider answered %d: %s", response.StatusCode, message)
	return llm.WithProviderWait(failure, response.Header.Get("Retry-After"), raw)
}
