// Проверка контракта промптов: инструкции тулов лежат файлами на английском, в коде их нет.
package news

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
	"unicode"
)

// описания полей инструментов живут в тегах jsonschema и остаются русскими.
var promptCodeFiles = []string{"tool.go"}

func TestToolCodeHasNoInstructionText(t *testing.T) {
	for _, name := range promptCodeFiles {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		// описания полей инструмента остаются русскими: это данные, а не инструкция
		tags := map[token.Pos]bool{}
		ast.Inspect(file, func(node ast.Node) bool {
			if field, ok := node.(*ast.Field); ok && field.Tag != nil {
				tags[field.Tag.Pos()] = true
			}
			return true
		})
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING || !cyrillic(literal.Value) || tags[literal.Pos()] {
				return true
			}
			t.Errorf("%s:%d: текст для модели написан в коде: %s", name, literal.Pos(), literal.Value)
			return true
		})
	}
}

func TestToolDescriptionsComeFromFiles(t *testing.T) {
	for name, text := range map[string]string{
		readNewsPromptFile: readNewsDescription,
		readOnePromptFile:  readOneDescription,
	} {
		if strings.TrimSpace(text) == "" {
			t.Fatalf("%s is empty", name)
		}
		if cyrillic(text) {
			t.Fatalf("%s is not English: %s", name, text)
		}
	}
}

func cyrillic(text string) bool {
	for _, r := range text {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}
