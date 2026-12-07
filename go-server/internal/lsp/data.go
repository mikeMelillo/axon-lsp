package lsp

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/index"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/typeinfo"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/xeto"
)

func siteRange(s typeinfo.Site) index.Range {
	return index.Range{Start: index.Position{Line: s.Line, Character: s.Column}, End: index.Position{Line: s.Line, Character: s.Column + len(s.Name)}}
}

type dataResolver struct {
	manager *index.Manager
	doc     xeto.HostDocument
	context string
	slots   map[int]map[string][]typeinfo.SymbolSlot
	specDoc bool
}

func (r *dataResolver) fields(dict int) map[string][]typeinfo.SymbolSlot {
	if dict < 0 {
		return nil
	}
	if slots, ok := r.slots[dict]; ok {
		return slots
	}
	node := r.doc.Dicts[dict]
	uri, name := r.context, node.Type
	if r.specDoc && node.Spec {
		name = node.Field
	}
	if name == "" && node.Field != "" {
		if parent := r.fields(node.Parent)[node.Field]; len(parent) == 1 {
			uri, name = parent[0].ContractURI(), parent[0].Base
		}
	}
	r.slots[dict] = r.manager.EffectiveSlotGroups(uri, name)
	return r.slots[dict]
}

func (r *dataResolver) member(dict int, pos index.Position, name string) []typeinfo.SymbolSlot {
	if dict >= 0 {
		for _, field := range r.doc.Dicts[dict].Fields {
			if field.Line != pos.Line || pos.Character < field.Column || pos.Character > field.Column+len(field.Name) {
				continue
			}
			if field.Name == name {
				return r.fields(dict)[name]
			}
		}
	}
	return nil
}

func (s *Server) dataRequest(msg requestMessage, params textDocumentPositionParams) error {
	uri, pos := params.TextDocument.URI, params.Position
	syntax := s.xetoDocument(uri)
	if syntax == nil {
		syntax = xeto.ParseDocument("")
	}
	source := syntax.Source
	doc := syntax.Host()
	r := dataResolver{manager: s.manager, doc: doc, context: s.manager.DataContext(uri), slots: map[int]map[string][]typeinfo.SymbolSlot{}}
	dict, prefix, member := doc.DataCursor(pos.Line, pos.Character)
	switch msg.Method {
	case "textDocument/completion":
		if schema, prefix, used, hasColon := syntax.MetadataKey(pos.Line, pos.Character); schema != "" {
			return s.writeResponse(msg.ID, s.manager.MetadataCompletions(schema, prefix, used, hasColon), nil)
		}
		if items, ok := r.constraintCompletions(syntax, pos, dict, prefix, member); ok {
			return s.writeResponse(msg.ID, items, nil)
		}
		result := index.CompletionList{Items: []index.CompletionItem{}}
		if dict < 0 && member {
			return s.writeResponse(msg.ID, s.manager.TypeCompletions(r.context, prefix), nil)
		}
		if dict >= 0 && member {
			used := map[string]bool{}
			for _, f := range doc.Dicts[dict].Fields {
				if f.Line != pos.Line || f.Column != pos.Character-len(prefix) {
					used[f.Name] = true
				}
			}
			for _, group := range r.fields(dict) {
				if len(group) != 1 {
					continue
				}
				slot := group[0]
				if used[slot.Name] || !strings.HasPrefix(slot.Name, prefix) {
					continue
				}
				insert := slot.Name
				if slot.Base != "Marker" {
					insert += ": "
				}
				result.Items = append(result.Items, index.CompletionItem{Label: slot.Name, InsertText: insert, Kind: 10, Detail: slot.Base + " · " + slot.QualifiedOwner(), Documentation: slot.Doc})
			}
			sort.Slice(result.Items, func(i, j int) bool { return result.Items[i].Label < result.Items[j].Label })
		} else if field, partial, quoted := syntax.ValueField(pos.Line, pos.Character); field != "" {
			if group := r.fields(dict)[field]; len(group) == 1 {
				slot := group[0]
				enums := s.manager.XetoSites(slot.ContractURI(), strings.TrimSuffix(slot.Base, "?"))
				if len(enums) == 1 && (enums[0].Base == "Enum" || enums[0].Base == "sys::Enum") {
					_, values := s.manager.HostDeclarations(enums[0].URI)
					for _, value := range values {
						if value.Owner != enums[0].Name || !strings.HasPrefix(value.Name, partial) {
							continue
						}
						insert := strconv.Quote(value.Name)
						if quoted {
							insert = value.Name
						}
						result.Items = append(result.Items, index.CompletionItem{Label: value.Name, InsertText: insert, Kind: 20, Detail: enums[0].Qualified(), Documentation: value.Doc})
					}
					return s.writeResponse(msg.ID, result, nil)
				}
			}
			if !quoted {
				return s.writeResponse(msg.ID, s.manager.TypeCompletions(r.context, partial), nil)
			}
		} else if prefix, ok := syntax.TypePrefix(pos.Line, pos.Character); ok {
			return s.writeResponse(msg.ID, s.manager.TypeCompletions(r.context, prefix), nil)
		}
		return s.writeResponse(msg.ID, result, nil)
	case "textDocument/hover", "textDocument/definition":
		var sites []typeinfo.SymbolSite
		name := syntax.NameAt(pos.Line, pos.Character)
		if slots := r.member(dict, pos, name); len(slots) != 0 {
			if msg.Method == "textDocument/definition" {
				return s.writeResponse(msg.ID, slotDefinitions(slots), nil)
			}
			return s.writeResponse(msg.ID, slotHover(slots), nil)
		} else if typeinfo.SimpleName(name) {
			sites = s.manager.XetoSites(r.context, name)
		}
		if len(sites) == 0 {
			return s.writeResponse(msg.ID, nil, nil)
		}
		if msg.Method == "textDocument/definition" {
			var locations []index.Location
			for _, site := range sites {
				locations = append(locations, index.Location{URI: site.URI, Range: siteRange(site.Site)})
			}
			return s.writeResponse(msg.ID, locations, nil)
		}
		if len(sites) != 1 {
			return s.writeResponse(msg.ID, nil, nil)
		}
		site := sites[0]
		return s.writeResponse(msg.ID, index.Hover{Contents: index.MarkupContent{Kind: "markdown", Value: "**" + site.Qualified() + "**: `" + site.Base + "`\n\n" + site.Doc}}, nil)
	case "textDocument/documentSymbol":
		lines := strings.Split(source, "\n")
		children := make([][]index.DocumentSymbol, len(doc.Dicts))
		var roots []index.DocumentSymbol
		for i := len(doc.Dicts) - 1; i >= 0; i-- {
			node := doc.Dicts[i]
			for _, f := range node.Fields {
				found := false
				for _, child := range children[i] {
					if child.Name == f.Name && child.SelectionRange.Start == siteRange(f).Start {
						found = true
						break
					}
				}
				if !found {
					children[i] = append(children[i], index.DocumentSymbol{Name: f.Name, Kind: 7, Range: siteRange(f), SelectionRange: siteRange(f)})
				}
			}
			sort.SliceStable(children[i], func(a, b int) bool { return children[i][a].Range.Start.Line < children[i][b].Range.Start.Line })
			name := node.Field
			if name == "" {
				name = node.Type
			}
			if name == "" {
				name = "Dict"
			}
			selection := siteRange(node.Selection)
			loc := index.Range{Start: selection.Start, End: index.Position{Line: node.EndLine, Character: len(utf16.Encode([]rune(lines[node.EndLine])))}}
			item := index.DocumentSymbol{Name: name, Kind: 19, Detail: node.Type, Range: loc, SelectionRange: selection, Children: children[i]}
			if node.Parent >= 0 {
				children[node.Parent] = append(children[node.Parent], item)
			} else {
				roots = append(roots, item)
			}
		}
		return s.writeResponse(msg.ID, roots, nil)
	case "textDocument/foldingRange":
		return s.writeResponse(msg.ID, hostFolds(doc), nil)
	default:
		return s.writeResponse(msg.ID, nil, nil)
	}
}

func hostFolds(doc xeto.HostDocument) []foldingRange {
	ranges := []foldingRange{}
	for _, node := range doc.Dicts {
		if node.EndLine > node.Line+1 {
			ranges = append(ranges, foldingRange{StartLine: node.Line, EndLine: node.EndLine - 1})
		}
	}
	return ranges
}

func (s *Server) hostSemanticTokens(msg requestMessage, params textDocumentPositionParams) error {
	data := []int{}
	uri := params.TextDocument.URI
	if strings.HasSuffix(uri, ".xeto") || strings.HasSuffix(uri, ".xetod") {
		syntax := s.xetoDocument(uri)
		if syntax == nil {
			return s.writeResponse(msg.ID, map[string]any{"data": data}, nil)
		}
		context := uri
		if strings.HasSuffix(uri, ".xetod") {
			context = s.manager.DataContext(uri)
		}
		doc := syntax.Host()
		classified := map[index.Position]int{}
		if strings.HasSuffix(uri, ".xetod") {
			r := dataResolver{manager: s.manager, doc: doc, context: context, slots: map[int]map[string][]typeinfo.SymbolSlot{}}
			for i, node := range doc.Dicts {
				valid := map[string]bool{}
				for name, group := range r.fields(i) {
					valid[name] = len(group) == 1
				}
				for _, field := range node.Fields {
					if valid[field.Name] {
						classified[siteRange(field).Start] = 2
					}
				}
			}
		} else {
			sites, slots := s.manager.HostDeclarations(uri)
			for _, slot := range slots {
				if slot.Base == "Marker" {
					classified[siteRange(slot.Site).Start] = 2
				}
			}
			for _, site := range sites {
				if site.Function {
					classified[siteRange(site.Site).Start] = 1
				}
			}
		}
		line, column := 0, 0
		for _, word := range doc.Words {
			kind := -1
			if value, ok := classified[index.Position{Line: word.Line, Character: word.Column}]; ok {
				kind = value
			} else if typeinfo.SimpleName(word.Name) || word.DocRef {
				if sites := s.manager.XetoSites(context, word.Name); len(sites) == 1 {
					kind = 0
					if sites[0].Function {
						kind = 1
					}
				}
			}
			if kind < 0 {
				continue
			}
			col := word.Column
			if line == word.Line {
				col -= column
			}
			data = append(data, word.Line-line, col, len(word.Name), kind, 0)
			line, column = word.Line, word.Column
		}
	}
	return s.writeResponse(msg.ID, map[string]any{"data": data}, nil)
}

func (s *Server) dispatchHostRequest(msg requestMessage) (bool, error) {
	var params textDocumentPositionParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return true, err
	}
	if msg.Method == "textDocument/semanticTokens/full" {
		return true, s.hostSemanticTokens(msg, params)
	}
	if strings.HasSuffix(params.TextDocument.URI, ".xetod") {
		return true, s.dataRequest(msg, params)
	}
	return false, nil
}
