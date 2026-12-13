// Реакция человека на реплику персонажа: коды, значки и строки для контекста.
package reaction

import "errors"

// реакция на запись, которая не является репликой персонажа.
var ErrNotAllowed = errors.New("reaction is allowed on a character reply only")

type Reaction string

const (
	Love     Reaction = "love"
	Laugh    Reaction = "laugh"
	Fire     Reaction = "fire"
	Confused Reaction = "confused"
)

var All = []Reaction{Love, Laugh, Fire, Confused}

func Parse(value string) (Reaction, bool) {
	for _, reaction := range All {
		if string(reaction) == value {
			return reaction, true
		}
	}
	return "", false
}

// Emoji это значок для пилюли и для контекста: в базе лежит код, человек видит значок.
func (r Reaction) Emoji() string {
	switch r {
	case Love:
		return "❤️"
	case Laugh:
		return "😄"
	case Fire:
		return "🔥"
	case Confused:
		return "😕"
	}
	return ""
}

// OnReply это реакция вместе с текстом реплики, на которую её поставили.
type OnReply struct {
	Seq      int64
	Reaction Reaction
	Reply    string
}
