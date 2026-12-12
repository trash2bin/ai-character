// Тесты схемы тула: валидный вызов, отказ «события нет» и отклонение лишних полей и выдуманных ссылок.
package life

import (
	"encoding/json"
	"testing"
)

func known() Known {
	return Known{
		Places:  []string{"avrora", "dvor"},
		Friends: []string{"marina", "olya"},
		Events:  []string{"remont-kresla-vyvezli"},
	}
}

func TestCreateEventAcceptsAValidCall(t *testing.T) {
	args := json.RawMessage(`{"text":"Кресла вывезли, стало гулко.","place":"avrora","friends":["marina"],` +
		`"event_ref":"remont-kresla-vyvezli","mood_impact":{"valence":0.1,"energy":-0.1,"tension":0.2}}`)
	detail, err := ParseCreateEvent(args, known())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if detail.Text == "" || detail.Place != "avrora" || len(detail.Friends) != 1 || detail.Impact.Valence != 0.1 {
		t.Fatalf("detail = %+v", detail)
	}
	if detail.None {
		t.Fatal("valid call marked as no event")
	}
}

func TestCreateEventAcceptsNoEvent(t *testing.T) {
	detail, err := ParseCreateEvent(json.RawMessage(`{"none":true}`), known())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !detail.None || detail.Text != "" {
		t.Fatalf("detail = %+v", detail)
	}
}

func TestCreateEventRejectsExtraFields(t *testing.T) {
	args := json.RawMessage(`{"text":"Что-то было.","weather":"дождь"}`)
	if _, err := ParseCreateEvent(args, known()); err == nil {
		t.Fatal("extra field accepted")
	}
}

func TestCreateEventRejectsInventedReferences(t *testing.T) {
	cases := map[string]string{
		"place":  `{"text":"Было.","place":"mars"}`,
		"friend": `{"text":"Было.","friends":["petya"]}`,
		"event":  `{"text":"Было.","event_ref":"vydumannoe"}`,
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseCreateEvent(json.RawMessage(args), known()); err == nil {
				t.Fatalf("invented %s accepted", name)
			}
		})
	}
}

func TestCreateEventRequiresTextWithoutNone(t *testing.T) {
	if _, err := ParseCreateEvent(json.RawMessage(`{}`), known()); err == nil {
		t.Fatal("empty call accepted")
	}
}

func TestCreateEventRejectsImpactOutsideRange(t *testing.T) {
	args := json.RawMessage(`{"text":"Было.","mood_impact":{"valence":1.5}}`)
	if _, err := ParseCreateEvent(args, known()); err == nil {
		t.Fatal("impact outside the range accepted")
	}
}

// объявление тула совпадает с проверкой: вызов проходит через ту же схему, что видит модель
func TestCreateEventSpecDeclaresTheSameCheck(t *testing.T) {
	spec, err := CreateEventSpec(known())
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if spec.Name != createEventName || spec.TimeoutMillis != createEventTimeout {
		t.Fatalf("spec = %+v", spec)
	}
	if err := spec.Validate(json.RawMessage(`{"text":"Было.","place":"dvor"}`)); err != nil {
		t.Fatalf("valid call rejected: %v", err)
	}
	if err := spec.Validate(json.RawMessage(`{"text":"Было.","place":"mars"}`)); err == nil {
		t.Fatal("invented place accepted")
	}
	if err := spec.Validate(json.RawMessage(`{"text":"Было.","extra":1}`)); err == nil {
		t.Fatal("extra field accepted")
	}
}

// схема строится из типа аргументов: чужие поля закрыты, а предел друзей объявлен
func TestCreateEventSchemaComesFromTheArguments(t *testing.T) {
	var schema struct {
		AdditionalProperties bool `json:"additionalProperties"`
		Properties           map[string]struct {
			MaxItems int     `json:"maxItems"`
			Minimum  float64 `json:"minimum"`
		} `json:"properties"`
	}
	spec, err := CreateEventSpec(known())
	if err != nil {
		t.Fatalf("spec: %v", err)
	}
	if err := json.Unmarshal(spec.Schema, &schema); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	if schema.AdditionalProperties {
		t.Fatal("schema allows extra fields")
	}
	if schema.Properties["friends"].MaxItems != 3 {
		t.Fatalf("friends maxItems = %d, want 3", schema.Properties["friends"].MaxItems)
	}
	if _, ok := schema.Properties["mood_impact"]; !ok {
		t.Fatal("schema lost the mood impact")
	}
}
