package xeto

import (
	"strings"
	"unicode/utf16"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/lexer"
)

// StructuralError describes a high-confidence brace error in host Xeto syntax.
type StructuralError struct {
	Line, Character, Length int
	Message                 string
}

// ValidateStructure ignores embedded metadata and strings. Missing closers are
// optionally included for save-time validation; declarations are never inferred
// from indentation, and bodyless signatures need no braces.
func ValidateStructure(source string, includeMissing bool) []StructuralError {
	text := structuralText(lexer.MaskComments(source).Text)
	stack := []StructuralError{}
	errors := []StructuralError{}
	for line, content := range strings.Split(text, "\n") {
		for offset, c := range content {
			column := len(utf16.Encode([]rune(content[:offset])))
			switch c {
			case '{':
				owner := StructuralError{Line: line, Character: column, Length: 1, Message: "Missing closing '}' for Xeto block"}
				prefix := content[:offset]
				if match := funcDeclPattern.FindStringSubmatchIndex(prefix); match != nil && !strings.Contains(prefix, "{") {
					name := prefix[match[2]:match[3]]
					owner.Character = len(utf16.Encode([]rune(prefix[:match[2]])))
					owner.Length = len(name)
					owner.Message = "Missing closing '}' for function " + name
				} else if strings.TrimSpace(prefix) == "+Funcs" {
					owner.Character = len(utf16.Encode([]rune(prefix[:strings.Index(prefix, "+Funcs")])))
					owner.Length = len("+Funcs")
					owner.Message = "Missing closing '}' for +Funcs"
				}
				stack = append(stack, owner)
			case '}':
				if len(stack) == 0 {
					errors = append(errors, StructuralError{line, column, 1, "Unexpected closing '}'"})
				} else {
					stack = stack[:len(stack)-1]
				}
			}
		}
	}
	if includeMissing {
		errors = append(errors, stack...)
	}
	return errors
}
