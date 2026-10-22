package scope

import (
	"strings"
	"testing"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/axon"
)

func TestRecursiveLambdaBinding(t *testing.T) {
	for _, initializer := range []string{
		"folder => visit(folder)",
		"(folder) => visit(folder)",
		"((folder => visit(folder)))",
		"folder => do\n  files.each(file => visit(file))\nend",
	} {
		t.Run(initializer, func(t *testing.T) {
			source := "visit(before)\nvisit: " + initializer + "\nvisit(after)"
			parsed := axon.Parse(source)
			if len(parsed.Errors) != 0 {
				t.Fatalf("invalid fixture: %#v", parsed.Errors)
			}
			model := Analyze(source, nil)
			if _, found := model.ResolveAt("visit", 0, 0); found {
				t.Fatal("lambda declaration must not be hoisted before its initializer")
			}
			offset := strings.Index(source, "visit(folder)")
			if offset < 0 {
				offset = strings.Index(source, "visit(file)")
			}
			prefix := source[:offset]
			pos := axon.Position{Line: strings.Count(prefix, "\n"), Character: len(prefix) - strings.LastIndex(prefix, "\n") - 1}
			binding, found := model.ResolveAt("visit", pos.Line, pos.Character)
			if !found || binding.Expression != initializer {
				t.Fatalf("recursive lambda must capture its declaration: %#v, found=%t", binding, found)
			}
			if !model.IsFunctionValue(&axon.NameExpr{Name: "visit"}, pos, func(string) bool { return false }) {
				t.Fatal("recursive binding must remain a Func value without an indexed signature")
			}
			if _, found := model.Resolve("visit", strings.Count(source, "\n")); !found {
				t.Fatal("lambda binding must remain visible after its initializer")
			}
		})
	}
}

func TestRecursiveBindingPreservesLexicalBoundaries(t *testing.T) {
	model := Analyze("outer: () => do\n visit: folder => do\n  files.each(visit => visit(folder))\n end\n visit(root)\nend\nvisit(root)", nil)
	if binding, found := model.ResolveAt("visit", 2, len("  files.each(visit => ")); !found || !binding.Parameter {
		t.Fatalf("callback parameter must shadow recursive binding: %#v, found=%t", binding, found)
	}
	if _, found := model.Resolve("visit", 4); !found {
		t.Fatal("recursive binding should remain visible within its owning function")
	}
	if _, found := model.Resolve("visit", 6); found {
		t.Fatal("recursive binding must not escape its owning function")
	}
	for _, source := range []string{
		"value: value + 1",
		"value: consume(value)",
		"value: items.map(item => value(item))",
		"value: (item => value(item))(null)",
	} {
		if parsed := axon.Parse(source); len(parsed.Errors) != 0 {
			t.Fatalf("invalid ordinary initializer fixture: %#v", parsed.Errors)
		}
		pos := strings.LastIndex(source, "value")
		if _, found := Analyze(source, nil).ResolveAt("value", 0, pos); found {
			t.Errorf("ordinary initializer must not gain recursive visibility: %s", source)
		}
	}
}
