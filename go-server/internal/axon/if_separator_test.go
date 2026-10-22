package axon

import "testing"

func TestIfPreservesFollowingDeclarationBoundary(t *testing.T) {
	for _, branch := range []string{
		"if(inputSpecs.isNull) inputSpecs = specs()",
		"if (cond) do\n  inputSpecs = specs()\nend",
		"if (cond) 1\nelse 2",
		"if (cond) do\n  1\nend\nelse do\n  2\nend",
		"if (cond) do\n  1\nelse if (other) do\n  2\nelse 3",
	} {
		for _, separator := range []string{"\n", "\n\n", ";\n"} {
			for _, literal := range []string{"[]", "[123]"} {
				source := "do\n" + branch + separator + "results: " + literal + "\nreturn results\nend"
				parsed := Parse(source)
				if len(parsed.Errors) != 0 || len(parsed.Expressions) != 1 {
					t.Errorf("following statement boundary lost in %q: %#v", source, parsed)
					continue
				}
				body, ok := parsed.Expressions[0].(*SequenceExpr)
				if !ok || len(body.Expressions) != 3 {
					t.Errorf("expected if, declaration, and return in %q: %#v", source, parsed.Expressions[0])
					continue
				}
				if _, ok := body.Expressions[0].(*IfExpr); !ok {
					t.Fatalf("expected first expression to remain an if: %#v", body.Expressions[0])
				}
				definition, ok := body.Expressions[1].(*BinaryExpr)
				if !ok || definition.Operator != ":" {
					t.Fatalf("expected results definition after if: %#v", body.Expressions[1])
				}
				if name, ok := definition.Left.(*NameExpr); !ok || name.Name != "results" {
					t.Fatalf("definition lost its name: %#v", definition.Left)
				}
				if _, ok := definition.Right.(*ListExpr); !ok {
					t.Fatalf("definition lost its List initializer: %#v", definition.Right)
				}
			}
		}
	}
}

func TestIfConditionDoesNotConsumeGroupedBranch(t *testing.T) {
	for _, source := range []string{
		`if(ready) (if(unlinked > 0) "mixed" else "linked") else "unlinked"`,
		`if(ready) ("linked") else ("unlinked")`,
		"if(ready)\n (if(unlinked > 0) \"mixed\" else \"linked\")\nelse \"unlinked\"",
	} {
		parsed := Parse(source + "\nfollowing: 1")
		if len(parsed.Errors) != 0 || len(parsed.Expressions) != 2 {
			t.Fatalf("grouped branch must not become a call on the condition: %s: %#v", source, parsed)
		}
		conditional, ok := parsed.Expressions[0].(*IfExpr)
		if !ok || conditional.Else == nil {
			t.Fatalf("if/else ownership lost: %#v", parsed.Expressions[0])
		}
		if _, ok := conditional.Then.(*GroupExpr); !ok {
			t.Fatalf("grouped then branch lost: %#v", conditional.Then)
		}
	}
}

func TestMultilineConditionalInitializer(t *testing.T) {
	const source = `association: if(not combined->completed.isEmpty) (if(unlinked > 0) "mixed" else "linked") else if(facets > 0 and specs > 0) "unlinked"
    else if(facets > 0) "facetsOnly" else "specOnly"
combined = combined.set("associationStatus", association).set("unlinkedCount", unlinked)`
	parsed := Parse(source)
	if len(parsed.Errors) != 0 || len(parsed.Expressions) != 2 {
		t.Fatalf("multiline initializer must remain a single declaration: %#v", parsed)
	}
	declaration, ok := parsed.Expressions[0].(*BinaryExpr)
	if !ok || declaration.Operator != ":" {
		t.Fatalf("association declaration lost: %#v", parsed.Expressions[0])
	}
	if declaration.Right.Span().End.Line != 1 {
		t.Fatalf("initializer must include the continued else chain: %#v", declaration.Right.Span())
	}
}

func TestMultilineConditionAndReturnMap(t *testing.T) {
	const source = `do
 if(prior["format"] != "classifier-result-v1" or prior["classifier"] != result->classifier or
     prior["contextVersion"] != result->contextVersion) throw "Classifier result identity mismatch"
 return {signature: combined->signature,
     associationStatus: association,
     resultUri: uri}
end`
	parsed := Parse(source)
	if len(parsed.Errors) != 0 || len(parsed.Expressions) != 1 {
		t.Fatalf("continued operators and comma-separated map entries must parse: %#v", parsed)
	}
	body := parsed.Expressions[0].(*SequenceExpr)
	if len(body.Expressions) != 2 {
		t.Fatalf("following return lost: %#v", body.Expressions)
	}
	returned := body.Expressions[1].(*ControlExpr).Expression.(*MapExpr)
	if len(returned.Entries) != 3 {
		t.Fatalf("continued map entries lost: %#v", returned)
	}
}
