// Фабрика провайдеров тулов: набор собирается под одну сессию, поэтому
// идентичность известна тулу с рождения и не приходит из аргументов модели.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/trash2bin/agentygo/core"
	agenttools "github.com/trash2bin/agentygo/tools"
)

// исполняет один тул в данных той сессии, под которую собран.
type Handler interface {
	Def() core.ToolDef
	Execute(context.Context, json.RawMessage) (json.RawMessage, error)
}

// получает идентичность сессии и решает, что этой сессии доступно.
type Builder func(core.SessionRef) Handler

type Factory struct {
	builders []Builder
}

func NewFactory(builders ...Builder) *Factory {
	return &Factory{builders: builders}
}

func (f *Factory) Provider(ref core.SessionRef) agenttools.ToolProvider {
	handlers := make([]Handler, 0, len(f.builders))
	for _, build := range f.builders {
		handlers = append(handlers, build(ref))
	}
	// порядок объявлений фиксирован: он попадает в запрос к модели и влияет на кеш префикса
	slices.SortFunc(handlers, func(left, right Handler) int {
		return strings.Compare(left.Def().Name, right.Def().Name)
	})
	for _, handler := range handlers {
		if err := validate(handler.Def()); err != nil {
			return broken{err: err}
		}
	}
	return &provider{handlers: handlers}
}

// объявление проверяется здесь, а не ядром: ядро пропускает негодный тул с записью
// в лог, и сессия молча осталась бы без него.
func validate(definition core.ToolDef) error {
	if definition.Name == "" {
		return errors.New("tool name is required")
	}
	if definition.TimeoutMillis == 0 {
		return fmt.Errorf("tool %q must declare timeout_millis", definition.Name)
	}
	if !json.Valid(definition.InputSchema) {
		return fmt.Errorf("tool %q has invalid JSON Schema", definition.Name)
	}
	return nil
}

// отдаёт ошибку сборки при первом же обращении: провайдер собирается без error.
type broken struct {
	err error
}

func (b broken) Discover(context.Context, []string) ([]core.ToolDef, error) { return nil, b.err }

func (b broken) Execute(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	return nil, b.err
}

type provider struct {
	handlers []Handler
}

func (p *provider) Discover(context.Context, []string) ([]core.ToolDef, error) {
	definitions := make([]core.ToolDef, 0, len(p.handlers))
	for _, handler := range p.handlers {
		definitions = append(definitions, handler.Def())
	}
	return definitions, nil
}

func (p *provider) Execute(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	for _, handler := range p.handlers {
		if handler.Def().Name == name {
			return handler.Execute(ctx, args)
		}
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}
