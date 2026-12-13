// Тесты предпочтений: они живут фактами памяти, отдаются отдельно и забываются по одному.
package memory

import (
	"context"
	"errors"
	"testing"
)

type fakeAdmin struct {
	facts   []Fact
	deleted []int64
	err     error
}

func (f *fakeAdmin) ListFacts(context.Context, string) ([]Fact, error) {
	return f.facts, f.err
}

func (f *fakeAdmin) CountActiveFacts(context.Context, string) (int, error) {
	return len(f.facts), f.err
}

func (f *fakeAdmin) ListFactHistory(context.Context, string, int64) ([]FactEvent, error) {
	return nil, f.err
}

func (f *fakeAdmin) FixFact(context.Context, string, int64, string, int) (Fact, error) {
	return Fact{}, f.err
}

func (f *fakeAdmin) DeleteFact(_ context.Context, _ string, id int64) error {
	if f.err != nil {
		return f.err
	}
	f.deleted = append(f.deleted, id)
	return nil
}

func preferencesOf() *fakeAdmin {
	return &fakeAdmin{facts: []Fact{
		{ID: 1, Subject: SubjectUser, Property: "работа", Value: "фельдшер"},
		{ID: 2, Subject: SubjectUser, Property: MannerProperty, Value: "просил говорить короче"},
		{ID: 3, Subject: SubjectUser, Property: "manner:теплота", Value: "не любит сюсюканье"},
		{ID: 4, Subject: SubjectFriend, SubjectRef: "marina", Property: "работа", Value: "врач"},
	}}
}

func TestPreferencesAreTheMannerFactsOnly(t *testing.T) {
	service := &Service{Store: preferencesOf()}
	preferences, err := service.Preferences(context.Background(), "u1")
	if err != nil {
		t.Fatalf("preferences: %v", err)
	}
	if len(preferences) != 2 {
		t.Fatalf("preferences = %+v, want the two manner facts", preferences)
	}
	for _, preference := range preferences {
		if !IsManner(preference.Property) {
			t.Fatalf("preference %+v is not a manner fact", preference)
		}
	}
}

func TestForgettingPreferencesDeletesOnlyThem(t *testing.T) {
	admin := preferencesOf()
	service := &Service{Store: admin}
	forgotten, err := service.ForgetPreferences(context.Background(), "u1")
	if err != nil {
		t.Fatalf("forget: %v", err)
	}
	if forgotten != 2 {
		t.Fatalf("forgotten = %d, want the two manner facts", forgotten)
	}
	if len(admin.deleted) != 2 || admin.deleted[0] != 2 || admin.deleted[1] != 3 {
		t.Fatalf("deleted = %v, want the manner facts only", admin.deleted)
	}
}

// отказ хранилища не выдаётся за успешное забывание
func TestForgettingPreferencesReportsTheFailure(t *testing.T) {
	service := &Service{Store: &fakeAdmin{err: errors.New("database is down")}}
	if _, err := service.ForgetPreferences(context.Background(), "u1"); err == nil {
		t.Fatal("forget returned no error")
	}
}

// свойство с именем после двоеточия это предпочтение, обычный факт им не является
func TestIsMannerReadsThePrefix(t *testing.T) {
	for _, property := range []string{"manner", "manner:краткость"} {
		if !IsManner(property) {
			t.Fatalf("%q is not read as a preference", property)
		}
	}
	for _, property := range []string{"mannerism", "man", "работа", ""} {
		if IsManner(property) {
			t.Fatalf("%q is read as a preference", property)
		}
	}
}
