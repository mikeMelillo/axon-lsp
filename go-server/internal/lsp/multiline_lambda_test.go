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

func TestMultilineCallbackParametersInHostDocuments(t *testing.T) {
	for _, fixture := range []struct{ name, parameters, arguments, returns, body, parameter, use, broken string }{
		{
			name: "pointHypotheses", parameters: "answers: Dict, vocabulary: Dict, ctx: Dict", arguments: "answers, vocabulary, ctx", returns: "List<of:Dict>",
			body: `do
    limit: ctx["facetLimit"]
    if(limit == null) limit = 3
    if(limit < 1) throw "facetLimit must be positive"
    hypotheses: []
    vocabulary->facets.each((options, facet)=> do
        ranked: options.map(o=>
            return {
                facet: facet,
                tags: o->markers,
                probability: answers[facet]->probabilities[o->key],
                question: facet,
                option: o->key
            }
        )
        ranked = ranked.sort((a,b)=> if(a->probability > b->probability) -1 else if(a->probability < b->probability) 1 else 0)
        hypotheses = hypotheses.addAll(ranked.findAll((r,i)=> i < limit and r->probability > 0))
    end)
    vocabulary->qualifiers.each((tag,i)=> do
        questionId: "q" + i.toStr
        prob: answers[questionId]->noul
        if(prob > 0) hypotheses = hypotheses.add({facet: "qualifier", tags: [tag], probability: prob, question: questionId})
    end)
    return hypotheses
end`,
			parameter: "o", use: "o->markers", broken: "missingOption->markers",
		},
		{
			name: "analysisGrid", parameters: "recommendations: Grid | List", arguments: "recommendations", returns: "Grid",
			body: `do
    if(not recommendations.isGrid) recommendations = recommendations.toGrid
    rows: []
    recommendations.each(p=> do
        identity: {id: p["id"], navName: p["navName"], equipRef: p["equipRef"]}
        rows = rows.add(identity.merge({section: "point", lookupStatus: p["lookupStatus"], evidenceStatus: p["evidenceStatus"],
            showAllComplete: p["showAllComplete"], errors: p["errors"]}))
        rows = rows.add(identity.merge(p["assessmentStatus"]).set("section", "assessmentStatus"))
        ["nameRecList", "metaRecList", "tokenRecList", "recommendedSpecMatrix"].each(field=>
            p[field].each(r=> rows = rows.add(r.merge(identity).set("section", field))))
    end)
    return rows.toGrid.addMeta(recommendations.meta)
end`,
			parameter: "field", use: `field))))`, broken: `missingField))))`,
		},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			if parsed := axon.Parse(fixture.body); len(parsed.Errors) != 0 {
				t.Fatalf("full user example must parse without recovery: %#v", parsed.Errors)
			}
			offset := strings.Index(fixture.body, fixture.use)
			line := strings.Count(fixture.body[:offset], "\n")
			column := offset - strings.LastIndex(fixture.body[:offset], "\n") - 1
			model := scope.Analyze(fixture.body, nil)
			if binding, found := model.ResolveAt(fixture.parameter, line, column); !found || !binding.Parameter {
				t.Fatalf("callback parameter lost: %#v, found=%t", binding, found)
			}
			if _, leaked := model.Resolve(fixture.parameter, strings.Count(fixture.body, "\n")); leaked {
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
					uri := "file:///workspace/" + fixture.name + "." + host
					prefix := "+Funcs {\n onboard_" + fixture.name + ": Func { " + fixture.parameters + ", returns: " + fixture.returns + "\n <axon:---\n"
					suffix := "\n --->\n }\n}"
					if host == "trio" {
						prefix = "name: onboard_" + fixture.name + "\nfunc\nsrc:\n (" + fixture.arguments + ") =>\n"
						suffix = ""
					}
					body := "    " + strings.ReplaceAll(fixture.body, "\n", "\n    ")
					doc := prefix + body + suffix
					validate := func(source string) []index.Diagnostic {
						s.setDocument(uri, source)
						m.UpdateDocument(uri, source)
						if host == "xeto" {
							return s.validateEmbeddedAxon(uri, source)
						}
						return diag.Validate(uri, source, m)
					}
					if diagnostics := validate(doc); len(diagnostics) != 0 {
						t.Fatalf("valid multiline callbacks must not warn: %#v", diagnostics)
					}
					broken := strings.Replace(doc, fixture.use, fixture.broken, 1)
					diagnostics := validate(broken)
					if len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Message, "missing") || diagnostics[0].Range.Start.Line != strings.Count(prefix, "\n")+line {
						t.Fatalf("genuine undefined names must still warn at host positions: %#v", diagnostics)
					}
					if diagnostics := validate(doc); len(diagnostics) != 0 {
						t.Fatalf("restoration retained stale diagnostics: %#v", diagnostics)
					}
				})
			}
		})
	}
}
