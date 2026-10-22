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

func TestRecursiveAndConditionalBindingsInHostDocuments(t *testing.T) {
	for _, fixture := range []struct {
		name, parameters, arguments, body, use, missing string
	}{
		{
			name: "recursive", parameters: "root: Uri, classifier: Dict, wanted: Dict", arguments: "root, classifier, wanted",
			body: `scanned: 0
matched: 0
groups: {}
errors: []
visit: folder=> do
    if(ioInfo(folder).has("mod")) ioDir(folder).each(file=> do
        if(file.has("dir")) visit(file->uri)
        else if(file->name.endsWith(".zinc")) do
            scanned = scanned + 1
            try do
                records: ioReadZinc(file->uri)
                if(records.size != 1) throw "Cache must contain one record"
                entry: records.first
                if(entry["format"] == "jev-cache-zinc-v1" and entry->identity->request->state["metadata"].isDict) do
                    signature: onboard_classifierSignature(entry->identity->request->state->metadata, classifier)
                    if(wanted.has(signature)) do
                        projected: onboard_recordedClassifierResult(entry, file->uri, classifier)
                        groupKey: projected->signature + ":" + projected->contextVersion
                        prior: groups[groupKey]
                        groups = groups.set(groupKey, if(prior.isNull) projected else onboard_mergeClassifierResults(prior, projected))
                        matched = matched + 1
                    end
                end
            end catch(err) errors = errors.add({uri: file->uri, error: err["dis"]})
        end
    end)
end
visit(root)`,
			use: "visit(file->uri)", missing: "missingVisit(file->uri)",
		},
		{
			name: "conditional", parameters: "result: Dict, opts: Dict", arguments: "result, opts",
			body: `files: onboard_classifierIndexFiles(result->classifier, opts)
key: onboard_cacheZinc({signature: result->signature, contextVersion: result->contextVersion}).ioDigest("SHA-256").ioToHex
directory: (files->resultsDir.toStr + key[0..1] + "/").parseUri
uri: (directory.toStr + key + ".zinc").parseUri
combined: result
prior: null
if(ioInfo(uri).has("mod")) do
    prior = ioReadZinc(uri).first
    if(prior["format"] != "classifier-result-v1" or prior["classifier"] != result->classifier or prior["signature"] != result->signature or
        prior["contextVersion"] != result->contextVersion) throw "Classifier result identity mismatch"
    combined = onboard_mergeClassifierResults(prior, result)
end
combined = combined.set("format", "classifier-result-v1")
facets: combined->variants.findAll(v=> v->step == "facets").size
specs: combined->variants.findAll(v=> v->step == "spec").size
linkedIds: combined->completed.flatMap(v=> [v["facet"], v["spec"]]).findAll(v=> v.isNonNull).unique
unlinked: combined->variants.findAll(v=> not linkedIds.contains(v->id)).size
association: if(not combined->completed.isEmpty) (if(unlinked > 0) "mixed" else "linked") else if(facets > 0 and specs > 0) "unlinked"
    else if(facets > 0) "facetsOnly" else "specOnly"
combined = combined.set("associationStatus", association).set("unlinkedCount", unlinked)
if(prior.isNull or onboard_cacheZinc(combined) != onboard_cacheZinc(prior))
    onboard_writeClassifierGrid(combined.toGrid, uri, directory)
return {signature: combined->signature, contextVersion: combined->contextVersion, resultUri: uri,
    classifier: combined->classifier, model: combined->context["model"], endpoint: combined->context["endpoint"],
    scope: combined->context["scope"], epoch: combined->context["epoch"], associationStatus: association,
    requestRefs: combined->variants.map(v=> v->requestRef).unique,
    facetCount: facets, specCount: specs, completedCount: combined->completed.size, unlinkedCount: unlinked}`,
			use: `combined.set("associationStatus", association)`, missing: `combined.set("associationStatus", missingAssociation)`,
		},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			parsed := axon.Parse(fixture.body)
			if len(parsed.Errors) != 0 {
				t.Fatalf("complete user example must parse without recovery: %#v", parsed.Errors)
			}
			if fixture.name == "conditional" {
				line := strings.Count(fixture.body[:strings.Index(fixture.body, fixture.use)], "\n")
				binding, found := scope.Analyze(fixture.body, nil).Resolve("association", line)
				if !found || !strings.HasSuffix(binding.Expression, `else "specOnly"`) {
					t.Fatalf("complete association initializer lost: %#v, found=%t", binding, found)
				}
			}
			for _, host := range []string{"xeto", "trio"} {
				t.Run(host, func(t *testing.T) {
					m, err := index.NewManager()
					if err != nil {
						t.Fatal(err)
					}
					m.SetMode(index.ModeSpecs)
					m.UpdateDocument("file:///workspace/helpers.xeto", `+Funcs {
  onboard_classifierSignature: Func { metadata: Dict, classifier: Dict, returns: Str }
  onboard_recordedClassifierResult: Func { entry: Dict, uri: Uri, classifier: Dict, returns: Dict }
  onboard_mergeClassifierResults: Func { prior: Dict, result: Dict, returns: Dict }
  onboard_classifierIndexFiles: Func { classifier: Dict, opts: Dict, returns: Dict }
  onboard_cacheZinc: Func { record: Dict, returns: Str }
  onboard_writeClassifierGrid: Func { grid: Grid, uri: Uri, directory: Uri }
  visit: Func { number: Number, requiredExtra: Number }
}`)
					s := NewServer(bytes.NewReader(nil), &bytes.Buffer{})
					s.manager = m
					uri := "file:///workspace/" + fixture.name + "." + host
					prefix := "+Funcs {\n runner: Func { " + fixture.parameters + ", returns: Dict\n <axon:---\n do\n"
					suffix := "\n end\n --->\n }\n}"
					if host == "trio" {
						prefix = "name: runner\nfunc\nsrc:\n (" + fixture.arguments + ") => do\n"
						suffix = "\n end"
					}
					body := "    " + strings.ReplaceAll(fixture.body, "\n", "\n    ")
					doc := prefix + body + suffix
					validate := func(doc string) []index.Diagnostic {
						s.setDocument(uri, doc)
						m.UpdateDocument(uri, doc)
						if host == "xeto" {
							return s.validateEmbeddedAxon(uri, doc)
						}
						return diag.Validate(uri, doc, m)
					}
					if diagnostics := validate(doc); len(diagnostics) != 0 {
						t.Fatalf("valid user example must not warn: %#v", diagnostics)
					}
					// Reuse the same document URI and manager through incomplete edits
					// and restoration, rather than testing only fresh complete files.
					for _, token := range []string{"=>", "(", ")", "else"} {
						if !strings.Contains(body, token) {
							continue
						}
						validate(prefix + strings.Replace(body, token, "", 1) + suffix)
						if diagnostics := validate(doc); len(diagnostics) != 0 {
							t.Fatalf("restoring %q retained stale diagnostics: %#v", token, diagnostics)
						}
					}
					if fixture.name == "recursive" && host == "xeto" {
						line := strings.Count(doc[:strings.Index(doc, fixture.use)], "\n")
						column := strings.Index(strings.Split(doc, "\n")[line], "visit(") + 1
						hover, handled, err := s.handleEmbeddedHover(uri, index.Position{Line: line, Character: column})
						if err != nil || !handled || hover == nil || !strings.Contains(hover.Contents.Value, "**visit**: `Func`") || strings.Contains(hover.Contents.Value, "requiredExtra") {
							t.Fatalf("recursive hover must resolve the local Func, not the indexed namesake: %#v, %v", hover, err)
						}
					}
					broken := strings.Replace(doc, fixture.use, fixture.missing, 1)
					line := strings.Count(broken[:strings.Index(broken, fixture.missing)], "\n")
					diagnostics := validate(broken)
					if len(diagnostics) != 1 || diagnostics[0].Range.Start.Line != line || !strings.Contains(diagnostics[0].Message, "missing") {
						t.Fatalf("genuine undefined name must still warn at its host line: %#v", diagnostics)
					}
				})
			}
		})
	}
}
