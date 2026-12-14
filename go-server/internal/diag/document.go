package diag

import (
	"strings"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/index"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/xeto"
)

type DocumentOptions struct {
	WarnMissingArguments bool
	IncludeMissingBraces bool
}

// CheckDocument runs the editor's checks against the supplied index and text.
// An already parsed Xeto document can be supplied by callers with an open buffer.
func CheckDocument(uri, source string, syntax *xeto.Document, manager *index.Manager, options DocumentOptions) []index.Diagnostic {
	diagnostics := []index.Diagnostic{}
	lower := strings.ToLower(uri)
	switch {
	case strings.HasSuffix(lower, ".axon"), strings.HasSuffix(lower, ".trio"):
		diagnostics = append(diagnostics, ValidateWithMissingArgumentWarnings(uri, source, manager, options.WarnMissingArguments)...)
	case strings.HasSuffix(lower, ".xeto"), strings.HasSuffix(lower, ".xetod"):
		if syntax == nil {
			syntax = xeto.ParseDocument(source)
		}
		if strings.HasSuffix(lower, ".xeto") {
			diagnostics = append(diagnostics, ValidateEmbeddedFunctions(uri, syntax.Functions(uri), manager, options.WarnMissingArguments)...)
			diagnostics = append(diagnostics, manager.DuplicatesForURI(uri)...)
			if strings.HasSuffix(uri, "/lib.xeto") {
				diagnostics = append(diagnostics, checkManifest(syntax, manager)...)
			}
		}
		for _, issue := range syntax.StructuralErrors(options.IncludeMissingBraces) {
			diagnostics = append(diagnostics, index.Diagnostic{
				Range: index.Range{
					Start: index.Position{Line: issue.Line, Character: issue.Character},
					End:   index.Position{Line: issue.Line, Character: issue.Character + issue.Length},
				},
				Message: issue.Message, Severity: 1,
			})
		}
	}
	return diagnostics
}

func ValidateEmbeddedFunctions(uri string, functions map[string]xeto.ParsedFunction, manager *index.Manager, warn bool) []index.Diagnostic {
	manager.ClearReferencesForURI(uri)
	var diagnostics []index.Diagnostic
	for _, fn := range functions {
		if fn.Embedded == nil || strings.TrimSpace(fn.Embedded.Text) == "" {
			continue
		}
		for _, d := range ValidateRegionWithTypes(uri, fn.Embedded.Text, manager, false, warn, fn.ParamTypes) {
			d.Range.Start.Line += fn.Embedded.StartLine
			d.Range.End.Line += fn.Embedded.StartLine
			diagnostics = append(diagnostics, d)
		}
	}
	return diagnostics
}

func checkManifest(doc *xeto.Document, manager *index.Manager) []index.Diagnostic {
	manifest, deps, supported := doc.ManifestDependencies()
	if !manifest || !supported {
		return nil
	}
	var diagnostics []index.Diagnostic
	for _, dep := range deps {
		if !manager.MissingLibrary(dep.Name) {
			continue
		}
		startLine, startCol := doc.Position(dep.Range.Start + 1)
		endLine, endCol := doc.Position(dep.Range.End - 1)
		diagnostics = append(diagnostics, index.Diagnostic{
			Range: index.Range{
				Start: index.Position{Line: startLine, Character: startCol},
				End:   index.Position{Line: endLine, Character: endCol},
			},
			Severity: 2,
			Message:  "Xeto dependency \"" + dep.Name + "\" was not found in indexed libraries",
		})
	}
	return diagnostics
}
