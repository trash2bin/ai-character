// Проверка контракта промптов: инструкция модели лежит файлом на английском, в коде её нет.
package life

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
	"unicode"
)

// promptFiles собирают промпт: русского текста в них быть не может.
// описания полей инструментов живут в тегах jsonschema и остаются русскими.
var promptFiles = []string{"generate.go"}

func TestPromptCodeHasNoInstructionText(t *testing.T) {
	for _, name := range promptFiles {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING || !cyrillic(literal.Value) {
				return true
			}
			t.Errorf("%s:%d: текст для модели написан в коде: %s", name, literal.Pos(), literal.Value)
			return true
		})
	}
}

// инструкция модели написана на английском: русский текст в контексте это контент канона
func TestGenerationSystemIsEnglish(t *testing.T) {
	system, err := generationSystem()
	if err != nil {
		t.Fatalf("generation system: %v", err)
	}
	if system == "" {
		t.Fatal("generation system is empty")
	}
	if cyrillic(system) {
		t.Fatalf("generation system carries Russian text:\n%s", system)
	}
}

func cyrillic(value string) bool {
	for _, r := range value {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}
