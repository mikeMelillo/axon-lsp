package lsp

import (
	"strings"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/index"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/typeinfo"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/xeto"
)

func slotDefinitions(slots []typeinfo.SymbolSlot) []index.Location {
	locations := make([]index.Location, 0, len(slots))
	for _, slot := range slots {
		locations = append(locations, index.Location{URI: slot.URI, Range: siteRange(slot.Site)})
	}
	return locations
}

func slotHover(slots []typeinfo.SymbolSlot) index.Hover {
	var text strings.Builder
	if len(slots) > 1 {
		text.WriteString("**Ambiguous inherited slot**\n\n")
	}
	for i, slot := range slots {
		if i != 0 {
			text.WriteString("\n\n")
		}
		text.WriteString("**" + slot.QualifiedOwner() + "." + slot.Name + "**")
		if slot.Base != "" {
			text.WriteString(": `" + slot.Base + "`")
		}
		if len(slots) == 1 && slot.Doc != "" {
			text.WriteString("\n\n" + slot.Doc)
		}
	}
	return index.Hover{Contents: index.MarkupContent{Kind: "markdown", Value: text.String()}}
}

func (r *dataResolver) constraintCompletions(doc *xeto.Document, pos index.Position, dict int, prefix string, member bool) (index.CompletionList, bool) {
	if dict < 0 {
		return index.CompletionList{}, false
	}
	field, valuePrefix, quoted := doc.ValueField(pos.Line, pos.Character)
	var constraint index.Constraint
	if (member || field != "") && !quoted {
		node := r.doc.Dicts[dict]
		group := r.fields(node.Parent)[node.Field]
		if len(group) == 1 {
			constraint = r.manager.SlotConstraint(group[0])
		} else if len(group) == 0 && node.Type != "" && node.Of != "" {
			explicit := typeinfo.SymbolSlot{
				Slot: typeinfo.Slot{Site: typeinfo.Site{Base: node.Type, Of: node.Of}},
				URI:  r.context,
			}
			constraint = r.manager.SlotConstraint(explicit)
		}
		if constraint.Kind != "query" {
			constraint = index.Constraint{}
		}
	}
	if field != "" && !quoted {
		prefix = valuePrefix
		if constraint.Kind == "" {
			group := r.fields(dict)[field]
			if len(group) > 1 {
				return index.CompletionList{Items: []index.CompletionItem{}}, true
			}
			if len(group) == 1 {
				constraint = r.manager.SlotConstraint(group[0])
			}
		}
	}
	if constraint.Kind == "" {
		return index.CompletionList{}, false
	}
	span := doc.ReplacementRange(pos.Line, pos.Character, prefix)
	line, start := doc.Position(span.Start)
	endLine, end := doc.Position(span.End)
	replace := index.Range{Start: index.Position{Line: line, Character: start}, End: index.Position{Line: endLine, Character: end}}
	return r.manager.ConstraintCompletions(r.context, constraint, prefix, replace), true
}

func (s *Server) manifestDiagnostics(doc *xeto.Document) []index.Diagnostic {
	manifest, deps, supported := doc.ManifestDependencies()
	if !manifest || !supported {
		return nil
	}
	var diagnostics []index.Diagnostic
	for _, dep := range deps {
		if !s.manager.MissingLibrary(dep.Name) {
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
