package xeto

import (
	"regexp"
	"strings"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/lexer"
)

var scaffoldHeader = regexp.MustCompile(`^\s*[A-Za-z_][A-Za-z0-9_]*\s*:\s*Func\s*$`)

// CanScaffoldFunc accepts only a fresh direct member of a +Funcs block.
// The caller supplies the source through the cursor, and the remaining line.
func CanScaffoldFunc(prefix, suffix string) bool {
	if strings.TrimSpace(suffix) != "" {
		return false
	}
	lines := strings.Split(prefix, "\n")
	if !scaffoldHeader.MatchString(lines[len(lines)-1]) {
		return false
	}
	masked := structuralText(lexer.MaskComments(prefix).Text)
	maskedLines := strings.Split(masked, "\n")
	if !scaffoldHeader.MatchString(maskedLines[len(maskedLines)-1]) {
		return false
	}
	stack := []bool{}
	for _, line := range maskedLines[:len(maskedLines)-1] {
		for i, c := range line {
			if c == '{' {
				stack = append(stack, strings.TrimSpace(line[:i]) == "+Funcs")
			}
			if c == '}' {
				if len(stack) == 0 {
					return false
				}
				stack = stack[:len(stack)-1]
			}
		}
	}
	return len(stack) > 0 && stack[len(stack)-1]
}
