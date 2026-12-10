// Разбор потока Chat Completions: дельты текста, размышлений и аргументов тулов
// превращаются в события llm.StreamEvent, а накопленное в готовое сообщение.
package llmclient

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"
)

type chunk struct {
	ID      string `json:"id"`
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int64 `json:"prompt_tokens"`
		CompletionTokens    int64 `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails struct {
			ReasoningTokens int64 `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Retry   string `json:"retry_after"`
	} `json:"error"`
}

type accumulator struct {
	requestID     string
	text          strings.Builder
	usage         core.Usage
	usageReported bool
	finishReason  string
	calls         map[int]*core.ToolCall
	order         []int
}

// потоки шлют по несколько строк data: на один payload, поэтому склейка идёт до пустой строки.
func decodeStream(body io.Reader, emit func(llm.StreamEvent) error) (llm.Response, bool, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
	state := accumulator{calls: make(map[int]*core.ToolCall)}
	var payload strings.Builder
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			if payload.Len() == 0 {
				continue
			}
			if done, err := state.dispatch(payload.String(), emit); err != nil || done {
				return state.response(err)
			}
			payload.Reset()
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		if payload.Len() > 0 {
			payload.WriteString("\n")
		}
		payload.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
	}
	if payload.Len() > 0 {
		if done, err := state.dispatch(payload.String(), emit); err != nil || done {
			return state.response(err)
		}
	}
	if err := scanner.Err(); err != nil {
		return state.response(fmt.Errorf("llm client: read stream: %w", err))
	}
	return state.response(nil)
}

func (a *accumulator) dispatch(payload string, emit func(llm.StreamEvent) error) (bool, error) {
	if payload == "[DONE]" {
		return true, nil
	}
	if err := a.consume([]byte(payload), emit); err != nil {
		return false, err
	}
	return false, nil
}

func (a *accumulator) consume(payload []byte, emit func(llm.StreamEvent) error) error {
	var decoded chunk
	if err := json.Unmarshal(payload, &decoded); err != nil {
		// мусор в потоке не ошибка провайдера: строку пропускаем, турн продолжаем
		return nil //nolint:nilerr // решение осознанное: см. комментарий выше
	}
	if decoded.Error != nil {
		message := strings.TrimSpace(decoded.Error.Message)
		if message == "" {
			message = strings.TrimSpace(decoded.Error.Type)
		}
		failure := fmt.Errorf("llm client: provider error: %s", message)
		return llm.WithProviderWait(failure, decoded.Error.Retry, payload)
	}
	if a.requestID == "" {
		a.requestID = decoded.ID
	}
	if decoded.Usage != nil {
		a.usageReported = true
		a.usage = core.Usage{
			InputTokens:     decoded.Usage.PromptTokens,
			OutputTokens:    decoded.Usage.CompletionTokens,
			ReasoningTokens: decoded.Usage.CompletionTokensDetails.ReasoningTokens,
			CacheReadTokens: decoded.Usage.PromptTokensDetails.CachedTokens,
		}
	}
	if len(decoded.Choices) == 0 {
		return nil
	}
	choice := decoded.Choices[0]
	if choice.FinishReason != "" {
		a.finishReason = choice.FinishReason
	}
	delta := choice.Delta
	if text := delta.ReasoningContent + delta.Reasoning; text != "" {
		if err := emit(llm.StreamEvent{Kind: core.EventThinking, Text: text}); err != nil {
			return err
		}
	}
	if delta.Content != "" {
		a.text.WriteString(delta.Content)
		if err := emit(llm.StreamEvent{Kind: core.EventText, Text: delta.Content}); err != nil {
			return err
		}
	}
	for _, fragment := range delta.ToolCalls {
		call := a.calls[fragment.Index]
		if call == nil {
			call = &core.ToolCall{}
			a.calls[fragment.Index] = call
			a.order = append(a.order, fragment.Index)
		}
		if fragment.ID != "" {
			call.ID = fragment.ID
		}
		if fragment.Function.Name != "" {
			call.Name = fragment.Function.Name
		}
		if fragment.Function.Arguments != "" {
			call.Arguments = append(call.Arguments, fragment.Function.Arguments...)
			if err := emit(llm.StreamEvent{
				Kind:     core.EventToolArgsDelta,
				Text:     fragment.Function.Arguments,
				ToolCall: &core.ToolCall{ID: call.ID, Name: call.Name},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// response собирает сообщение и превращает причину остановки в ошибку там, где ответ неполный.
func (a *accumulator) response(failure error) (llm.Response, bool, error) {
	if failure != nil {
		return llm.Response{Usage: a.usage}, !a.usageReported, failure
	}
	switch a.finishReason {
	case "length", "content_filter":
		return llm.Response{Usage: a.usage},
			!a.usageReported,
			fmt.Errorf("llm client: response cut short by provider: %s", a.finishReason)
	}
	message := core.Message{Role: core.RoleAssistant}
	if a.text.Len() > 0 {
		message.Parts = append(message.Parts, core.Part{Kind: "text", Text: a.text.String()})
	}
	for _, index := range a.order {
		call := a.calls[index]
		if call.ID == "" {
			// ядро выбрасывает результаты с пустым идентификатором, и история осталась бы с висящим вызовом
			call.ID = fmt.Sprintf("call_%s_%d", a.requestID, index)
		}
		if len(call.Arguments) == 0 {
			call.Arguments = json.RawMessage("{}")
		}
		message.Parts = append(message.Parts, core.Part{Kind: "tool_call", ToolCall: call})
	}
	if len(message.Parts) == 0 {
		return llm.Response{Usage: a.usage}, !a.usageReported, errors.New("llm client: stream ended without content")
	}
	return llm.Response{Message: message, Usage: a.usage, ProviderRequestID: a.requestID}, !a.usageReported, nil
}
