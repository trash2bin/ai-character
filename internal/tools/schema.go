// Схема аргументов тула и строгое чтение вызова: обе стороны из одного типа,
// поэтому объявление не может разойтись с проверкой.
package tools

import (
	"bytes"
	"encoding/json"
	"fmt"

	agenttools "github.com/trash2bin/agentygo/tools"
)

// отдаёт схему аргументов In тем же генератором, что у ядра.
func SchemaOf[In any]() (json.RawMessage, error) {
	return agenttools.SchemaOf[In]()
}

// для тулов с постоянным типом аргументов: расхождение типа с генератором
// это ошибка сборки, а не повод отдать модели пустую схему.
func MustSchema[In any]() json.RawMessage {
	raw, err := SchemaOf[In]()
	if err != nil {
		panic(fmt.Sprintf("tool schema for %T: %v", new(In), err))
	}
	return raw
}

// читает аргументы строго: лишние поля отбиваются до проверки значений.
func Decode[In any](args json.RawMessage) (In, error) {
	var in In
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		return in, err
	}
	return in, nil
}
