package axon

import "testing"

func TestShortNamesAreIdentifiersAndLambdaParameters(t *testing.T) {
	for _, name := range []string{"m", "na"} {
		t.Run(name, func(t *testing.T) {
			parsed := Parse(name)
			if len(parsed.Errors) != 0 || len(parsed.Expressions) != 1 {
				t.Fatalf("identifier did not parse: %#v", parsed)
			}
			if value, ok := parsed.Expressions[0].(*NameExpr); !ok || value.Name != name {
				t.Fatalf("%s must be an identifier, not a marker literal: %#v", name, parsed.Expressions[0])
			}
			for _, source := range []string{
				"moves.each(" + name + "=> do\n consume(" + name + "->old)\nend)",
				"moves.each((" + name + ")=> " + name + "->new)",
				"moves.each " + name + "=> " + name + "->old",
			} {
				parsed := Parse(source)
				if len(parsed.Errors) != 0 || len(parsed.Expressions) != 1 {
					t.Fatalf("valid callback must parse without recovery: %s: %#v", source, parsed)
				}
				call := parsed.Expressions[0].(*CallExpr)
				lambda, ok := call.Arguments[0].(*LambdaExpr)
				if !ok || len(lambda.Parameters) != 1 || lambda.Parameters[0] != name {
					t.Fatalf("callback parameter lost: %#v", call.Arguments)
				}
			}
		})
	}
}
