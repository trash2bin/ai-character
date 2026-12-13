// Память как инструменты модели: факты с источником, поиск по индексу и запись только в ходе.
package memory

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SubjectKind отвечает, о ком факт: о человеке, о персонаже или о друге.
type SubjectKind string

const (
	SubjectUser      SubjectKind = "user"
	SubjectCharacter SubjectKind = "character"
	SubjectFriend    SubjectKind = "friend"
)

// FactStatus это место факта в жизни: активен, вытеснен новым или удалён человеком.
type FactStatus string

const (
	FactActive     FactStatus = "active"
	FactSuperseded FactStatus = "superseded"
	FactDeleted    FactStatus = "deleted"
)

// Kind различает записи индекса: эпизод диалога, сводка, факт и лор мира.
type Kind string

const (
	KindEpisode Kind = "episode"
	KindSummary Kind = "summary"
	KindFact    Kind = "fact"
	KindLore    Kind = "lore"
)

// Source это реплика человека, из которой взят факт: другой опоры у памяти нет.
type Source struct {
	ConversationID string
	Seq            int64
}

// MannerProperty помечает предпочтение к манере общения: свойство живёт отдельным блоком контекста.
const MannerProperty = "manner"

// IsManner отвечает, предпочтение это или обычный факт: у предпочтения есть имя после двоеточия.
func IsManner(property string) bool {
	return property == MannerProperty || strings.HasPrefix(property, MannerProperty+":")
}

// Fact запомненное свойство субъекта вместе с источником.
type Fact struct {
	ID         int64
	UserID     string
	Subject    SubjectKind
	SubjectRef string
	Property   string
	Value      string
	Importance int
	Source     Source
	Status     FactStatus
	Superseded int64
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// FactEvent это шаг истории факта: кто и что с ним сделал.
type FactEvent struct {
	ID       int64
	Action   string
	Actor    string
	Snapshot json.RawMessage
	At       time.Time
}

// Hit это найденная запись индекса с близостью к запросу.
type Hit struct {
	Kind  Kind
	RefID string
	Text  string
	Score float64
	At    time.Time
}

// SearchQuery описывает поиск: скоуп приходит из сессии, виды и лимит из аргументов.
type SearchQuery struct {
	UserID        string
	Vector        []float32
	Model         string
	Kinds         []Kind
	Limit         int
	MinSimilarity float64
}

// Record это запись индекса: текст, вектор и модель, которой вектор посчитан.
type Record struct {
	Kind      Kind
	RefID     string
	UserID    string
	Text      string
	Embedding []float32
	Model     string
	Dims      int
}

// Subject разбирает аргументы записи: друг без ссылки не существует, чужих видов нет.
func SubjectOf(kind SubjectKind, ref string) (SubjectKind, string, error) {
	ref = strings.TrimSpace(ref)
	switch kind {
	case SubjectUser, SubjectCharacter:
		if ref != "" {
			return "", "", fmt.Errorf("subject_ref is only for a friend")
		}
		return kind, "", nil
	case SubjectFriend:
		if ref == "" {
			return "", "", errors.New("subject_ref is required for a friend")
		}
		return kind, ref, nil
	default:
		return "", "", fmt.Errorf("unknown subject %q", kind)
	}
}

var (
	ErrFactConflict   = errors.New("an active fact about this property already exists")
	ErrSourceNotFound = errors.New("the source message does not exist")
	ErrSourceNotUser  = errors.New("the source message is not from the person")
	ErrSourceForeign  = errors.New("the source message belongs to another dialog")
	ErrUnknownFact    = errors.New("the fact to replace does not exist")
	ErrUnknownFriend  = errors.New("the friend does not exist")
	ErrNotDeletable   = errors.New("only facts about the person can be deleted")
)
