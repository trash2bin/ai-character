// Тесты объявлений: схема строится из типов и не расходится с проверкой значений.
package compaction

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSummarySchemaIsGeneratedFromTheStruct(t *testing.T) {
	spec, err := SummarySpec(DefaultSettings())
	if err != nil {
		t.Fatalf("summary spec: %v", err)
	}
	var schema struct {
		Type                 string   `json:"type"`
		AdditionalProperties *bool    `json:"additionalProperties"`
		Required             []string `json:"required"`
		Properties           map[string]struct {
			Type  string `json:"type"`
			Items struct {
				Type                 string   `json:"type"`
				Required             []string `json:"required"`
				AdditionalProperties *bool    `json:"additionalProperties"`
				Properties           map[string]struct {
					Type    string            `json:"type"`
					Enum    []string          `json:"enum"`
					Minimum *float64          `json:"minimum"`
					Title   string            `json:"title"`
					Default json.RawMessage   `json:"default"`
					Extra   map[string]string `json:"-"`
				} `json:"properties"`
			} `json:"items"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(spec.Schema, &schema); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	if schema.Type != "object" || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
		t.Fatalf("schema does not close the object: %s", spec.Schema)
	}
	if strings.Join(schema.Required, ",") != "narrative,open_threads" {
		t.Fatalf("required = %v, want narrative and open_threads", schema.Required)
	}
	if got := schema.Properties["open_threads"].Type; got != "array" {
		t.Fatalf("open_threads is %q, want array", got)
	}
	threads := schema.Properties["open_threads"].Items
	if threads.Type != "object" {
		t.Fatalf("open_threads items are %q, want object", threads.Type)
	}
	if strings.Join(threads.Required, ",") != "text,status,since_seq" {
		t.Fatalf("thread required = %v", threads.Required)
	}
	status := threads.Properties["status"]
	if strings.Join(status.Enum, ",") != "open,waiting" {
		t.Fatalf("status enum = %v, want open and waiting", status.Enum)
	}
	since := threads.Properties["since_seq"]
	if since.Type != "integer" || since.Minimum == nil || *since.Minimum != 1 {
		t.Fatalf("since_seq = %+v, want integer with minimum 1", since)
	}
}

func TestHintSchemaIsGeneratedFromTheStruct(t *testing.T) {
	spec, err := HintSpec()
	if err != nil {
		t.Fatalf("hint spec: %v", err)
	}
	if spec.Name != HintTool || spec.TimeoutMillis <= 0 {
		t.Fatalf("hint spec = %+v", spec)
	}
	var schema struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(spec.Schema, &schema); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	if strings.Join(schema.Required, ",") != "important" {
		t.Fatalf("required = %v, want important", schema.Required)
	}
	if !strings.Contains(string(spec.Schema), `"type":"array"`) {
		t.Fatalf("hint schema has no list: %s", spec.Schema)
	}
}

func TestSpecsRejectArgumentsOutsideTheSchema(t *testing.T) {
	spec, err := SummarySpec(DefaultSettings())
	if err != nil {
		t.Fatalf("summary spec: %v", err)
	}
	// форма отбивается объявлением, значения — проверкой сводки
	if err := spec.Validate(json.RawMessage(`{"narrative":"Кот захромал.","open_threads":[],"extra":1}`)); err == nil {
		t.Fatal("extra field accepted")
	}
	for _, args := range []string{
		`{"narrative":"Кот захромал.","open_threads":[{"text":"Кот","status":"closed","since_seq":1}]}`,
		`{"narrative":"Кот захромал.","open_threads":[{"text":"Кот","status":"open","since_seq":0}]}`,
	} {
		if err := spec.Validate(json.RawMessage(args)); !errors.Is(err, ErrInvalidSummary) {
			t.Fatalf("arguments %s accepted: %v", args, err)
		}
	}
	valid := `{"narrative":"Кот захромал.","open_threads":[{"text":"Кот","status":"waiting","since_seq":7}]}`
	if err := spec.Validate(json.RawMessage(valid)); err != nil {
		t.Fatalf("valid arguments refused: %v", err)
	}
}
