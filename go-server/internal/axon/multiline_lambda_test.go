package axon

import "testing"

func TestLambdaBodyAfterNewline(t *testing.T) {
	for _, source := range []string{
		"items.map(o=>\n return {tags: o->markers, option: o->key})",
		`items.each(field=>
 p[field].each(r=> rows = rows.add(r.set("section", field))))`,
		"items.map((o)=>\n return o->key)",
		"items.each((field, i)=>\n do\n consume(field, i)\n end)",
		"items.map(o=> // comment before the body\n\n return o->key)",
		"items.map(o=>\r\n return o->key)",
	} {
		t.Run(source, func(t *testing.T) {
			parsed := Parse(source)
			if len(parsed.Errors) != 0 || len(parsed.Expressions) != 1 {
				t.Fatalf("multiline lambda must parse without recovery: %#v", parsed)
			}
			call, ok := parsed.Expressions[0].(*CallExpr)
			if !ok || len(call.Arguments) != 1 {
				t.Fatalf("callback must remain one call argument: %#v", parsed.Expressions)
			}
			lambda, ok := call.Arguments[0].(*LambdaExpr)
			if !ok || lambda.Body == nil || lambda.Body.Span().Start.Line <= lambda.Span().Start.Line {
				t.Fatalf("body must belong to the lambda across the newline: %#v", call.Arguments[0])
			}
		})
	}
}

func TestMissingMultilineLambdaBodyDoesNotConsumeFollowingStatement(t *testing.T) {
	parsed := Parse("items.map(o=>\n)\nfollowing: 1")
	if len(parsed.Errors) == 0 {
		t.Fatal("missing lambda body must remain a parse error")
	}
	for _, expression := range parsed.Expressions {
		if declaration, ok := expression.(*BinaryExpr); ok && declaration.Operator == ":" {
			if name, ok := declaration.Left.(*NameExpr); ok && name.Name == "following" {
				return
			}
		}
	}
	t.Fatal("missing callback body swallowed the following declaration")
}
