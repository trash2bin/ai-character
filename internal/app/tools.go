// Заглушка провайдера тулов: доменные тулы приезжают в своих change'ах,
// до тех пор сессия собирается без них.
package app

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/trash2bin/agentygo/core"
)

type noTools struct{}

func (noTools) Discover(context.Context, []string) ([]core.ToolDef, error) { return nil, nil }

func (noTools) Execute(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	return nil, errors.New("no tools are registered")
}
