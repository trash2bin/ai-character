// Сборка тела запроса Chat Completions из доменных сообщений и описаний тулов.
package llmclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/trash2bin/agentygo/core"
	"github.com/trash2bin/agentygo/llm"
)

func encodeRequest(request llm.Request) ([]byte, error) {
	if request.ThinkingBudget > 0 && request.ThinkingEffort == "" {
		// диалект знает только уровень усилия: молча выключить thinking нельзя
		return nil, errors.New("llm client: thinking budget is not supported, declare effort in the model registry")
	}
	tools, err := encodeTools(request)
	if err != nil {
		return nil, err
	}
	wire := map[string]any{
		"model":          request.Model,
		"messages":       encodeMessages(request.Messages),
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if len(tools) > 0 {
		wire["tools"] = tools
	}
	if request.Final {
		// тулы остаются в теле, запрещается только вызов: часть шлюзов отвергает
		// tool_choice без объявленных тулов
		wire["tool_choice"] = "none"
	}
	if request.ThinkingEffort != "" {
		wire["reasoning_effort"] = request.ThinkingEffort
	}
	return json.Marshal(wire)
}

func encodeTools(request llm.Request) ([]any, error) {
	tools := make([]any, 0, len(request.Tools))
	for _, definition := range request.Tools {
		if len(definition.InputSchema) == 0 || !json.Valid(definition.InputSchema) {
			return nil, fmt.Errorf("tool %q has invalid input schema", definition.Name)
		}
		var parameters any
		if err := json.Unmarshal(definition.InputSchema, &parameters); err != nil {
			return nil, fmt.Errorf("decode schema for tool %q: %w", definition.Name, err)
		}
		tools = append(tools, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        definition.Name,
				"description": definition.Description,
				"parameters":  parameters,
			},
		})
	}
	return tools, nil
}

// текст и вызовы одного сообщения склеиваются в одно сообщение ассистента,
// результаты тулов уходят отдельными сообщениями роли tool, как требует диалект.
func encodeMessages(messages []core.Message) []any {
	encoded := make([]any, 0, len(messages))
	for _, message := range messages {
		var text strings.Builder
		var calls []any
		var results []any
		for _, part := range message.Parts {
			switch {
			case part.ToolCall != nil:
				calls = append(calls, encodeToolCall(part.ToolCall))
			case part.ToolResult != nil:
				results = append(results, map[string]any{
					"role":         string(core.RoleTool),
					"tool_call_id": part.ToolResult.CallID,
					"content":      resultContent(part.ToolResult),
				})
			default:
				text.WriteString(partText(part))
			}
		}
		if text.Len() > 0 || len(calls) > 0 {
			entry := map[string]any{"role": string(message.Role)}
			if text.Len() > 0 {
				entry["content"] = text.String()
			} else {
				entry["content"] = nil
			}
			if len(calls) > 0 {
				entry["tool_calls"] = calls
			}
			encoded = append(encoded, entry)
		}
		encoded = append(encoded, results...)
	}
	return encoded
}

func encodeToolCall(call *core.ToolCall) map[string]any {
	arguments := string(call.Arguments)
	if arguments == "" {
		arguments = "{}"
	}
	return map[string]any{
		"id":   call.ID,
		"type": "function",
		"function": map[string]any{
			"name":      call.Name,
			"arguments": arguments,
		},
	}
}

// результат-строка разворачивается: модель должна видеть текст, а не его JSON-экранирование.
func resultContent(result *core.ToolResult) string {
	if result.Error != "" {
		return result.Error
	}
	raw := strings.TrimSpace(string(result.Output))
	if raw == "" {
		return ""
	}
	var unwrapped string
	if err := json.Unmarshal(result.Output, &unwrapped); err == nil {
		return unwrapped
	}
	return raw
}

func partText(part core.Part) string {
	if part.Text != "" {
		return part.Text
	}
	if len(part.Data) > 0 {
		return string(part.Data)
	}
	return ""
}
