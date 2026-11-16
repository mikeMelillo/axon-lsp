package lsp

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/axon"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/diag"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/index"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/scope"
)

func TestMigrationShortNamedCallbackParameters(t *testing.T) {
	const body = `do
    dryRun: if(opts["dryRun"].isNull) true else opts["dryRun"]
    if(not dryRun.isBool) throw "dryRun must be Bool"
    if(moves.isEmpty) throw "Provide old/new QName mappings"
    replacements: {}
    moves.each(m=> do
        if(spec(m->old,false).isNull or spec(m->new,false).isNull) throw "Mappings require old/new spec QName strings"
        if(m->old == m->new or replacements.has(m->old)) throw "Duplicate or unchanged old QName"
        replacements = replacements.set(m->old,m->new)
    end)
end`
	for _, name := range []string{"m", "na"} {
		source := strings.ReplaceAll(body, "m=>", name+"=>")
		source = strings.ReplaceAll(source, "m->", name+"->")
		t.Run(name, func(t *testing.T) {
			parsed := axon.Parse(source)
			if len(parsed.Errors) != 0 {
				t.Fatalf("migration callback must parse without recovery: %#v", parsed.Errors)
			}
			model := scope.Analyze(source, nil)
			binding, found := model.Resolve(name, 6)
			if !found || !binding.Parameter {
				t.Fatalf("callback parameter not scoped: %#v, found=%t", binding, found)
			}
			if _, found := model.Resolve(name, 10); found {
				t.Fatal("callback parameter escaped its lambda")
			}
			for _, host := range []string{"xeto", "trio"} {
				t.Run(host, func(t *testing.T) {
					m, err := index.NewManager()
					if err != nil {
						t.Fatal(err)
					}
					m.SetMode(index.ModeSpecs)
					s := NewServer(bytes.NewReader(nil), &bytes.Buffer{})
					s.manager = m
					uri := "file:///workspace/migrate." + host
					prefix := "+Funcs {\n onboard_migrateSpecQNames: Func <admin> { moves: List<of:Dict>, opts: Dict <axon:\"{}\">, returns: Grid\n <axon:---\n"
					suffix := "\n --->\n }\n}"
					if host == "trio" {
						prefix = "name: onboard_migrateSpecQNames\nfunc\nsrc:\n (moves, opts: {}) =>\n"
						suffix = ""
					}
					text := "    " + strings.ReplaceAll(source, "\n", "\n    ")
					doc := prefix + text + suffix
					validate := func(doc string) []index.Diagnostic {
						s.setDocument(uri, doc)
						m.UpdateDocument(uri, doc)
						if host == "xeto" {
							return s.validateEmbeddedAxon(uri, doc)
						}
						return diag.Validate(uri, doc, m)
					}
					if diagnostics := validate(doc); len(diagnostics) != 0 {
						t.Fatalf("valid migration callback warned: %#v", diagnostics)
					}
					broken := strings.Replace(doc, "spec("+name+"->old", "spec(missingMove->old", 1)
					diagnostics := validate(broken)
					if len(diagnostics) != 1 || diagnostics[0].Message != "Undefined variable: missingMove" || diagnostics[0].Range.Start.Line != strings.Count(prefix, "\n")+6 {
						t.Fatalf("genuine undefined receiver must warn at its host line: %#v", diagnostics)
					}
					if diagnostics := validate(doc); len(diagnostics) != 0 {
						t.Fatalf("restoration retained diagnostics: %#v", diagnostics)
					}
				})
			}
		})
	}
}
