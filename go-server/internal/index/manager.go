package index

import (
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/cache"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/fantom"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/trio"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/typeinfo"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/xeto"
)

const (
	symbolKindFunction = 12
	maxScanDepth       = 4
)

type Manager struct {
	mu                     sync.RWMutex
	mode                   Mode
	ignoreBundledXetoCache bool
	coreVariants           map[string][]cache.FunctionVariant
	CoreFuncs              map[string]Symbol
	ExternalFuncs          map[string]Symbol
	LocalFuncs             map[string]Symbol
	ReferencesMap          map[string][]Location
	workspaceFileSymbols   map[string]map[string]Symbol
	externalFileSymbols    map[string]map[string]Symbol
	workspaceFileSpecs     map[string]map[string]struct{}
	externalFileSpecs      map[string]map[string]struct{}
	documentSymbols        map[string][]DocumentSymbol
	workspaceRoots         []ScanRoot
	extraRoots             []ScanRoot
	archives               map[string]archiveSource
	archiveOwners          map[string]string
	bundledTypes           []typeinfo.Library
	workspaceFileTypes     map[string]typeinfo.Document
	externalFileTypes      map[string]typeinfo.Document
	typeCatalog            *typeinfo.Catalog
	duplicateDiagnostics   map[string][]Diagnostic
}

func NewManager() (*Manager, error) {
	core, err := cache.LoadEmbeddedFunctions()
	if err != nil {
		return nil, err
	}
	types, err := cache.LoadEmbeddedTypes()
	if err != nil {
		return nil, err
	}
	mgr := &Manager{
		mode:                 ModeAuto,
		coreVariants:         core,
		CoreFuncs:            map[string]Symbol{},
		ExternalFuncs:        map[string]Symbol{},
		LocalFuncs:           map[string]Symbol{},
		ReferencesMap:        map[string][]Location{},
		workspaceFileSymbols: map[string]map[string]Symbol{},
		externalFileSymbols:  map[string]map[string]Symbol{},
		workspaceFileSpecs:   map[string]map[string]struct{}{},
		externalFileSpecs:    map[string]map[string]struct{}{},
		documentSymbols:      map[string][]DocumentSymbol{},
		archives:             map[string]archiveSource{},
		archiveOwners:        map[string]string{},
		bundledTypes:         types,
		workspaceFileTypes:   map[string]typeinfo.Document{},
		externalFileTypes:    map[string]typeinfo.Document{},
	}
	mgr.rebuildCoreFuncsLocked()
	mgr.rebuildTypeCatalogLocked()
	return mgr, nil
}

func (m *Manager) AddReference(name string, location Location) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ReferencesMap[name] = append(m.ReferencesMap[name], location)
}

func (m *Manager) ClearReferencesForURI(uri string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, refs := range m.ReferencesMap {
		filtered := refs[:0]
		for _, loc := range refs {
			if loc.URI != uri {
				filtered = append(filtered, loc)
			}
		}
		m.ReferencesMap[name] = filtered
	}
}

func (m *Manager) SetMode(mode Mode) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch mode {
	case ModeDefs, ModeSpecs, ModeAuto:
		m.mode = mode
	default:
		m.mode = ModeAuto
	}
	m.rebuildCoreFuncsLocked()
	m.rebuildLocalFuncsLocked()
}

func (m *Manager) SetIgnoreBundledXetoCache(ignore bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ignoreBundledXetoCache = ignore
	m.rebuildCoreFuncsLocked()
	m.rebuildTypeCatalogLocked()
}

func (m *Manager) UpdateLocalIndex(workspaceRoot string) {
	m.SetWorkspaceRoots([]ScanRoot{{Path: workspaceRoot, Kind: ScanRootWorkspace, Label: "workspace"}})
}

func (m *Manager) SetWorkspaceRoots(roots []ScanRoot) {
	paths := normalizeScanRoots(roots)
	fileSymbols := map[string]map[string]Symbol{}
	fileSpecs := map[string]map[string]struct{}{}
	fileTypes := map[string]typeinfo.Document{}
	docSymbols := map[string][]DocumentSymbol{}
	archives := map[string]map[string]string{}
	for _, root := range paths {
		label := workspaceRootLabel(root)
		scanRoot(root.Path, func(uri string, symbols map[string]Symbol, docs []DocumentSymbol, syntax *xeto.Document) {
			if syntax != nil {
				fileSpecs[uri] = syntax.SpecNames()
				fileTypes[uri] = typeDocument(uri, syntax)
			}
			if len(symbols) > 0 {
				fileSymbols[uri] = annotateSymbols(symbols, label, OriginLocal)
			}
			if len(docs) > 0 {
				docSymbols[uri] = docs
			}
		}, func(path string, entries map[string]string) { archives[fileURI(path)] = entries })
	}
	m.mu.Lock()
	removeDocumentSymbols(m.documentSymbols, m.workspaceFileSymbols, fileSymbols)
	m.workspaceRoots = paths
	m.workspaceFileSymbols = fileSymbols
	m.workspaceFileSpecs = fileSpecs
	m.workspaceFileTypes = fileTypes
	mergeDocumentSymbols(m.documentSymbols, docSymbols)
	m.replaceArchivesLocked(OriginLocal, archives)
	m.rebuildLocalFuncsLocked()
	m.rebuildExternalFuncsLocked()
	m.rebuildTypeCatalogLocked()
	m.mu.Unlock()
}

func (m *Manager) SetExtraRoots(roots []ScanRoot) {
	paths := normalizeScanRoots(roots)
	externalFileSymbols := map[string]map[string]Symbol{}
	externalFileSpecs := map[string]map[string]struct{}{}
	fileTypes := map[string]typeinfo.Document{}
	docSymbols := map[string][]DocumentSymbol{}
	archives := map[string]map[string]string{}
	m.mu.RLock()
	workspaceRoots := append([]ScanRoot(nil), m.workspaceRoots...)
	m.mu.RUnlock()
	for _, root := range paths {
		label := rootLabel(root)
		scanRoot(root.Path, func(uri string, symbols map[string]Symbol, docs []DocumentSymbol, syntax *xeto.Document) {
			if isUnderAnyRoot(pathFromURI(uri), workspaceRoots) {
				return
			}
			if syntax != nil {
				externalFileSpecs[uri] = syntax.SpecNames()
				fileTypes[uri] = typeDocument(uri, syntax)
			}
			if len(symbols) > 0 {
				externalFileSymbols[uri] = annotateSymbols(symbols, label, OriginExternal)
			}
			if len(docs) > 0 {
				docSymbols[uri] = docs
			}
		}, func(path string, entries map[string]string) {
			if !isUnderAnyRoot(path, workspaceRoots) {
				archives[fileURI(path)] = entries
			}
		})
	}
	m.mu.Lock()
	removeDocumentSymbols(m.documentSymbols, m.externalFileSymbols, m.workspaceFileSymbols)
	m.extraRoots = paths
	m.externalFileSymbols = externalFileSymbols
	m.externalFileSpecs = externalFileSpecs
	m.externalFileTypes = fileTypes
	mergeDocumentSymbols(m.documentSymbols, docSymbols)
	m.replaceArchivesLocked(OriginExternal, archives)
	m.rebuildExternalFuncsLocked()
	m.rebuildTypeCatalogLocked()
	m.mu.Unlock()
}

func (m *Manager) UpdateDocument(uri, content string) {
	if strings.EqualFold(filepath.Ext(pathFromURI(uri)), ".xetod") {
		return // Data instances consume the catalog and never contribute declarations.
	}
	if strings.HasPrefix(uri, "axon-ext:/") || strings.EqualFold(filepath.Ext(pathFromURI(uri)), ".xetolib") {
		return
	}
	uri = normalizeSourceURI(uri)
	symbols, docs, syntax := parseURIContent(uri, content)
	path := pathFromURI(uri)
	m.mu.Lock()
	defer m.mu.Unlock()
	label, origin := m.classifyPathLocked(path)
	if len(symbols) == 0 {
		delete(m.workspaceFileSymbols, uri)
		delete(m.externalFileSymbols, uri)
		delete(m.documentSymbols, uri)
	} else {
		annotated := annotateSymbols(symbols, label, origin)
		if origin == OriginExternal {
			m.externalFileSymbols[uri] = annotated
			delete(m.workspaceFileSymbols, uri)
		} else {
			m.workspaceFileSymbols[uri] = annotated
			delete(m.externalFileSymbols, uri)
		}
		m.documentSymbols[uri] = docs
	}
	if syntax != nil {
		if origin == OriginExternal {
			m.externalFileSpecs[uri] = syntax.SpecNames()
			m.externalFileTypes[uri] = typeDocument(uri, syntax)
			delete(m.workspaceFileTypes, uri)
		} else {
			m.workspaceFileSpecs[uri] = syntax.SpecNames()
			m.workspaceFileTypes[uri] = typeDocument(uri, syntax)
			delete(m.externalFileTypes, uri)
		}
	} else {
		delete(m.workspaceFileSpecs, uri)
		delete(m.externalFileSpecs, uri)
		delete(m.workspaceFileTypes, uri)
		delete(m.externalFileTypes, uri)
	}
	m.rebuildLocalFuncsLocked()
	m.rebuildExternalFuncsLocked()
	if strings.HasSuffix(strings.ToLower(path), ".xeto") {
		m.rebuildTypeCatalogLocked()
	}
}

func (m *Manager) RemoveDocument(uri string) {
	if strings.HasPrefix(uri, "axon-ext:/") {
		return
	}
	uri = normalizeSourceURI(uri)
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.EqualFold(filepath.Ext(pathFromURI(uri)), ".xetolib") {
		m.removeArchiveLocked(fileURI(pathFromURI(uri)))
	}
	delete(m.workspaceFileSymbols, uri)
	delete(m.externalFileSymbols, uri)
	delete(m.documentSymbols, uri)
	delete(m.workspaceFileSpecs, uri)
	delete(m.externalFileSpecs, uri)
	delete(m.workspaceFileTypes, uri)
	delete(m.externalFileTypes, uri)
	m.rebuildLocalFuncsLocked()
	m.rebuildExternalFuncsLocked()
	if ext := strings.ToLower(filepath.Ext(pathFromURI(uri))); ext == ".xeto" || ext == ".xetolib" {
		m.rebuildTypeCatalogLocked()
	}
}

// HasSpecName reports whether a name is declared by any indexed Xeto source.
func (m *Manager) HasSpecName(name string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, files := range []map[string]map[string]struct{}{m.workspaceFileSpecs, m.externalFileSpecs} {
		for _, names := range files {
			if _, ok := names[name]; ok {
				return true
			}
		}
	}
	return false
}

func (m *Manager) GetCompletions() CompletionList {
	return m.GetCompletionsForURI("")
}

func (m *Manager) GetCompletionsForURI(uri string) CompletionList {
	m.mu.RLock()
	defer m.mu.RUnlock()
	merged := m.mergedLocked(normalizeSourceURI(uri))
	items := make([]CompletionItem, 0, len(merged))
	for _, symbol := range merged {
		items = append(items, CompletionItem{
			Label:  symbol.Name,
			Kind:   symbol.ItemKind,
			Detail: detailFor(symbol),
			Documentation: MarkupContent{
				Kind:  "plaintext",
				Value: symbol.Doc,
			},
		})
	}
	return CompletionList{IsIncomplete: false, Items: items}
}

func (m *Manager) GetDocumentSymbols(uri string) []DocumentSymbol {
	m.mu.RLock()
	defer m.mu.RUnlock()
	docURI := normalizeSourceURI(uri)
	symbols := m.documentSymbols[docURI]
	copySymbols := make([]DocumentSymbol, len(symbols))
	copy(copySymbols, symbols)
	seen := map[Position]bool{}
	for _, sym := range symbols {
		seen[sym.SelectionRange.Start] = true
	}
	for _, site := range m.typeCatalog.DocumentSites(docURI) {
		loc := siteLocation(site)
		if !seen[loc.Range.Start] {
			copySymbols = append(copySymbols, DocumentSymbol{Name: site.Name, Kind: siteKind(site), Range: loc.Range, SelectionRange: loc.Range, Detail: site.Base})
		}
	}
	slots := m.typeCatalog.DocumentSlots(docURI)
	for i := range copySymbols {
		spec := &copySymbols[i]
		if spec.Kind != 5 {
			continue
		}
		var children []DocumentSymbol
		for _, slot := range slots {
			if slot.Owner != spec.Name || slot.OwnerLine != spec.SelectionRange.Start.Line {
				continue
			}
			r := slotLocation(slot).Range
			children = append(children, DocumentSymbol{Name: slot.Name, Detail: slot.Base, Kind: 7, Range: r, SelectionRange: r})
			if r.End.Line > spec.Range.End.Line || r.End.Line == spec.Range.End.Line && r.End.Character > spec.Range.End.Character {
				spec.Range.End = r.End
			}
		}
		if len(children) > 0 {
			spec.Children = children
		}
	}
	sortDocumentSymbols(copySymbols)
	return copySymbols
}

func (m *Manager) GetWorkspaceSymbols(query string) []WorkspaceSymbol {
	m.mu.RLock()
	defer m.mu.RUnlock()
	query = strings.ToLower(strings.TrimSpace(query))
	results := make([]WorkspaceSymbol, 0, len(m.LocalFuncs)+len(m.ExternalFuncs))
	winners := m.mergedLocked("")
	for _, symbol := range winners {
		if item, ok := workspaceSymbolFor(symbol, query); ok {
			// Named Xeto entries are emitted by qualified identity below.
			if m.typeCatalog.NamedFunction(item.Location.URI, item.Name) {
				continue
			}
			results = append(results, item)
		}
	}
	m.typeCatalog.EachGroup(func(sites []typeinfo.SymbolSite) {
		site := sites[0]
		if !strings.Contains(strings.ToLower(site.Qualified()), query) {
			return
		}
		if site.Function {
			if site.Library == "" {
				return
			} // already included via the simple-name winner
			// An unqualified workspace/Trio override also shadows lower-tier
			// callables in a simple-name search. Explicit QNames stay browsable.
			_, workspaceSite := m.workspaceFileTypes[site.URI]
			if winner, ok := winners[site.Name]; ok && winner.Origin != OriginCore && !workspaceSite && winner.Location != nil && !strings.Contains(query, "::") && !m.typeCatalog.NamedFunction(winner.Location.URI, site.Name) {
				return
			}
		}
		loc := siteLocation(site)
		results = append(results, WorkspaceSymbol{Name: site.Name, ContainerName: site.Library, Kind: siteKind(site), Location: loc, Detail: site.Base})
	})
	sortWorkspaceSymbols(results, query)
	if len(results) > 200 {
		results = results[:200]
	}
	return results
}

func (m *Manager) BuildHover(funcName string) *Hover {
	return m.BuildHoverForURI(funcName, "")
}

func (m *Manager) BuildHoverForURI(funcName, uri string) *Hover {
	symbol, ok := m.FindFunctionForURI(funcName, uri)
	if !ok {
		return nil
	}
	sections := []string{"**" + symbol.Name + "**: `Func`", "```axon\n" + detailFor(symbol) + "\n```"}
	if source := sourceLabel(symbol); source != "" {
		sections = append(sections, "Source: `"+source+"`")
	}
	if doc := normalizedDoc(symbol.Doc); doc != "" {
		sections = append(sections, doc)
	}
	return &Hover{Contents: MarkupContent{Kind: "markdown", Value: strings.Join(sections, "\n\n")}}
}

func detailFor(symbol Symbol) string {
	detail := symbol.Name + symbol.ArgsStr
	if symbol.ReturnType != "" {
		detail += " -> " + symbol.ReturnType
	}
	return detail
}

func (m *Manager) GetDefinition(symbol string) *Location {
	return m.GetDefinitionForURI(symbol, "")
}

func (m *Manager) GetDefinitionForURI(symbol, uri string) *Location {
	winner, ok := m.FindFunctionForURI(symbol, uri)
	if loc := winner.Location; ok && loc != nil {
		copy := *loc
		return &copy
	}
	return nil
}

func (m *Manager) FindFunction(name string) (Symbol, bool) {
	return m.FindFunctionForURI(name, "")
}

func (m *Manager) FindFunctionForURI(name, uri string) (Symbol, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	uri = normalizeSourceURI(uri)
	return m.findFunctionLocked(name, uri)
}

// findFunctionLocked is shared by lookup and completion. Source ownership wins
// before provider model: browsing external/archive sources must not override
// workspace winners.
func (m *Manager) findFunctionLocked(name, uri string) (Symbol, bool) {
	_, archive := m.archiveOwners[uri]
	if symbol, ok := m.workspaceFileSymbols[uri][name]; ok {
		if !archive {
			return symbol, true
		}
	}
	if symbol, ok := m.LocalFuncs[name]; ok {
		return symbol, true
	}
	if symbol, ok := m.externalFileSymbols[uri][name]; ok {
		return symbol, true
	}
	if symbol, ok := m.ExternalFuncs[name]; ok {
		return symbol, true
	}
	symbol, ok := m.coreSymbolLocked(name, uri)
	return symbol, ok
}

func (m *Manager) coreSymbolLocked(name, uri string) (Symbol, bool) {
	if strings.HasSuffix(strings.ToLower(uri), ".xeto") {
		if variants := m.coreVariants[name]; len(variants) > 0 {
			variant, ok := m.resolveCoreVariantLocked(variants, ModeSpecs)
			if ok {
				return symbolFromVariant(variant), true
			}
		}
	}
	symbol, ok := m.CoreFuncs[name]
	return symbol, ok
}

func (m *Manager) GetReferences(symbol string) []Location {
	m.mu.RLock()
	defer m.mu.RUnlock()
	refs := m.ReferencesMap[symbol]
	copyRefs := make([]Location, len(refs))
	copy(copyRefs, refs)
	return copyRefs
}

func (m *Manager) BuildSignatureHelp(funcName string) *SignatureHelp {
	return m.BuildSignatureHelpForURI(funcName, "")
}

func (m *Manager) BuildSignatureHelpForURI(funcName, uri string) *SignatureHelp {
	symbol, ok := m.FindFunctionForURI(funcName, uri)
	if !ok {
		return nil
	}
	return SignatureHelpForSymbol(symbol)
}

func normalizedDoc(doc string) string {
	trimmed := strings.TrimSpace(doc)
	if trimmed == "" || trimmed == "No documentation available." {
		return ""
	}
	return trimmed
}

func sourceLabel(symbol Symbol) string {
	return symbol.SourceRoot
}

func (m *Manager) rebuildLocalFuncsLocked() {
	mode := m.effectiveLocalModeLocked()
	local := make(map[string]Symbol)
	uris := make([]string, 0, len(m.workspaceFileSymbols))
	for uri := range m.workspaceFileSymbols {
		uris = append(uris, uri)
	}
	m.sortSourceURIsLocked(uris)
	for _, uri := range uris {
		for name, symbol := range m.workspaceFileSymbols[uri] {
			existing, ok := local[name]
			// Editable sources outrank archives; model rank breaks ties within each class.
			_, archive := m.archiveOwners[uri]
			existingArchive := false
			if existing.Location != nil {
				_, existingArchive = m.archiveOwners[existing.Location.URI]
			}
			if !ok || (!archive && existingArchive) || (archive == existingArchive && localSymbolRank(symbol, mode) < localSymbolRank(existing, mode)) {
				local[name] = symbol
			}
		}
	}
	m.LocalFuncs = local
}

func (m *Manager) rebuildExternalFuncsLocked() {
	external := make(map[string]Symbol)
	for _, root := range m.extraRoots {
		uris := make([]string, 0)
		for uri := range m.externalFileSymbols {
			path := m.sourcePathLocked(uri)
			if isUnderRoot(path, root.Path) && !isUnderAnyRoot(path, m.workspaceRoots) {
				uris = append(uris, uri)
			}
		}
		m.sortSourceURIsLocked(uris)
		for _, uri := range uris {
			for name, symbol := range m.externalFileSymbols[uri] {
				if _, exists := external[name]; !exists {
					external[name] = symbol
				}
			}
		}
	}
	m.ExternalFuncs = external
}

func (m *Manager) rebuildCoreFuncsLocked() {
	core := make(map[string]Symbol, len(m.coreVariants))
	for name, variants := range m.coreVariants {
		variant, ok := m.resolveCoreVariantLocked(variants, m.mode)
		if !ok {
			continue
		}
		core[name] = symbolFromVariant(variant)
	}
	m.CoreFuncs = core
}

func (m *Manager) resolveCoreVariantLocked(variants []cache.FunctionVariant, mode Mode) (cache.FunctionVariant, bool) {
	if m.ignoreBundledXetoCache {
		filtered := make([]cache.FunctionVariant, 0, len(variants))
		for _, variant := range variants {
			if variant.SourceModel != "specs" {
				filtered = append(filtered, variant)
			}
		}
		variants = filtered
	}
	return resolveVariantForMode(variants, mode)
}

func (m *Manager) mergedLocked(uri string) map[string]Symbol {
	merged := make(map[string]Symbol, len(m.CoreFuncs)+len(m.ExternalFuncs)+len(m.LocalFuncs))
	for _, candidates := range []map[string]Symbol{
		m.CoreFuncs, m.ExternalFuncs, m.LocalFuncs,
		m.externalFileSymbols[uri], m.workspaceFileSymbols[uri],
	} {
		for name := range candidates {
			if _, exists := merged[name]; exists {
				continue
			}
			if symbol, ok := m.findFunctionLocked(name, uri); ok {
				merged[name] = symbol
			}
		}
	}
	return merged
}

func (m *Manager) classifyPathLocked(path string) (string, SymbolOrigin) {
	for _, root := range m.workspaceRoots {
		if isUnderRoot(path, root.Path) {
			return workspaceRootLabel(root), OriginLocal
		}
	}
	for _, root := range m.extraRoots {
		if isUnderRoot(path, root.Path) {
			return rootLabel(root), OriginExternal
		}
	}
	return "workspace", OriginLocal
}

func parseURIContent(uri, content string) (symbols map[string]Symbol, docs []DocumentSymbol, syntax *xeto.Document) {
	switch strings.ToLower(filepath.Ext(pathFromURI(uri))) {
	case ".fan":
		symbols, docs = fromFantom(fantom.ParseURIContent(uri, content))
	case ".xeto":
		syntax = xeto.ParseDocument(content)
		symbols, docs = fromXeto(syntax.Functions(uri))
	case ".trio", ".axon":
		symbols, docs = fromTrio(trio.ParseURIContent(uri, content))
	}
	return
}

func fromTrio(parsed map[string]trio.ParsedFunction) (map[string]Symbol, []DocumentSymbol) {
	result := make(map[string]Symbol, len(parsed))
	docSymbols := make([]DocumentSymbol, 0, len(parsed))
	for _, symbol := range parsed {
		result[symbol.Name] = Symbol{
			Name:       symbol.Name,
			Kind:       KindFunction,
			Doc:        normalizedDoc(symbol.Doc),
			ArgsStr:    symbol.ArgsStr,
			Params:     symbol.Params,
			ReturnType: symbol.ReturnType,
			ItemKind:   symbol.Kind,
			Location: &Location{URI: symbol.URI, Range: Range{
				Start: Position{Line: symbol.StartLine, Character: symbol.StartChar},
				End:   Position{Line: symbol.EndLine, Character: symbol.EndChar},
			}},
			Origin:      OriginLocal,
			SourceKind:  "workspace",
			SourceModel: "defs",
			SourceID:    "workspaceDefs",
		}
		selectionRange := Range{Start: Position{Line: symbol.StartLine, Character: symbol.StartChar}, End: Position{Line: symbol.EndLine, Character: symbol.EndChar}}
		rangeValue := Range{Start: selectionRange.Start, End: Position{Line: symbol.ScopeEndLine, Character: symbol.ScopeEndChar}}
		docSymbols = append(docSymbols, DocumentSymbol{Name: symbol.Name, Detail: symbol.ArgsStr, Kind: symbolKindFunction, Range: rangeValue, SelectionRange: selectionRange})
	}
	sortDocumentSymbols(docSymbols)
	return result, docSymbols
}

func fromFantom(parsed map[string]fantom.ParsedFunction) (map[string]Symbol, []DocumentSymbol) {
	result := make(map[string]Symbol, len(parsed))
	docSymbols := make([]DocumentSymbol, 0, len(parsed))
	for _, symbol := range parsed {
		result[symbol.Name] = Symbol{
			Name:     symbol.Name,
			Kind:     KindFunction,
			Doc:      normalizedDoc(symbol.Doc),
			ArgsStr:  symbol.ArgsStr,
			Params:   symbol.Params,
			ItemKind: symbol.Kind,
			Location: &Location{URI: symbol.URI, Range: Range{
				Start: Position{Line: symbol.StartLine, Character: symbol.StartChar},
				End:   Position{Line: symbol.EndLine, Character: symbol.EndChar},
			}},
			Origin:      OriginLocal,
			SourceKind:  "workspace",
			SourceModel: "specs",
			SourceID:    "workspaceFantomAxon",
		}
		rangeValue := Range{Start: Position{Line: symbol.StartLine, Character: symbol.StartChar}, End: Position{Line: symbol.EndLine, Character: symbol.EndChar}}
		docSymbols = append(docSymbols, DocumentSymbol{Name: symbol.Name, Detail: symbol.ArgsStr, Kind: symbolKindFunction, Range: rangeValue, SelectionRange: rangeValue})
	}
	sortDocumentSymbols(docSymbols)
	return result, docSymbols
}

func fromXeto(parsed map[string]xeto.ParsedFunction) (map[string]Symbol, []DocumentSymbol) {
	result := make(map[string]Symbol, len(parsed))
	docSymbols := make([]DocumentSymbol, 0, len(parsed))
	for _, symbol := range parsed {
		result[symbol.Name] = Symbol{
			Name:          symbol.Name,
			Kind:          KindFunction,
			Doc:           normalizedDoc(symbol.Doc),
			ArgsStr:       symbol.ArgsStr,
			Params:        symbol.Params,
			ParamTypes:    symbol.ParamTypes,
			ParamDefaults: symbol.ParamDefaults,
			ReturnType:    symbol.ReturnType,
			ItemKind:      3,
			Location: &Location{URI: symbol.URI, Range: Range{
				Start: Position{Line: symbol.StartLine, Character: symbol.StartChar},
				End:   Position{Line: symbol.StartLine, Character: symbol.StartChar + len(symbol.Name)},
			}},
			Origin:      OriginLocal,
			SourceKind:  "workspace",
			SourceModel: "specs",
			SourceID:    "workspaceXetoFunc",
		}
		rangeValue := Range{Start: Position{Line: symbol.StartLine, Character: symbol.StartChar}, End: Position{Line: symbol.EndLine, Character: symbol.EndChar}}
		selectionRange := Range{Start: rangeValue.Start, End: Position{Line: symbol.StartLine, Character: symbol.StartChar + len(symbol.Name)}}
		docSymbols = append(docSymbols, DocumentSymbol{Name: symbol.Name, Detail: detailFor(result[symbol.Name]), Kind: symbolKindFunction, Range: rangeValue, SelectionRange: selectionRange})
	}
	sortDocumentSymbols(docSymbols)
	return result, docSymbols
}

func sortDocumentSymbols(symbols []DocumentSymbol) {
	sort.Slice(symbols, func(i, j int) bool {
		if symbols[i].Range.Start.Line == symbols[j].Range.Start.Line {
			return symbols[i].Range.Start.Character < symbols[j].Range.Start.Character
		}
		return symbols[i].Range.Start.Line < symbols[j].Range.Start.Line
	})
}

func workspaceSymbolFor(symbol Symbol, query string) (WorkspaceSymbol, bool) {
	if symbol.Location == nil {
		return WorkspaceSymbol{}, false
	}
	nameLower := strings.ToLower(symbol.Name)
	if query != "" && !strings.Contains(nameLower, query) {
		return WorkspaceSymbol{}, false
	}
	return WorkspaceSymbol{Name: symbol.Name, Kind: symbolKindFunction, Location: *symbol.Location, Detail: detailFor(symbol)}, true
}

func symbolFromVariant(fn cache.FunctionVariant) Symbol {
	var loc *Location
	if fn.LocationURI != "" {
		loc = &Location{URI: fn.LocationURI, Range: Range{
			Start: Position{Line: fn.Range.Start.Line, Character: fn.Range.Start.Character},
			End:   Position{Line: fn.Range.End.Line, Character: fn.Range.End.Character},
		}}
	}
	return Symbol{
		Name:          fn.Name,
		Kind:          KindFunction,
		Doc:           normalizedDoc(fn.Doc),
		ArgsStr:       fn.ArgsStr,
		Params:        fn.Params,
		ParamTypes:    fn.ParamTypes,
		ParamDefaults: fn.ParamDefaults,
		ReturnType:    strings.TrimSpace(fn.ReturnType),
		ItemKind:      fn.Kind,
		Location:      loc,
		Origin:        OriginCore,
		SourceRoot:    variantSourceLabel(fn),
		SourceKind:    fn.SourceKind,
		SourceModel:   fn.SourceModel,
		SourceVersion: fn.SourceVersion,
		SourceID:      fn.SourceID,
	}
}

func resolveVariantForMode(variants []cache.FunctionVariant, mode Mode) (cache.FunctionVariant, bool) {
	if len(variants) == 0 {
		return cache.FunctionVariant{}, false
	}
	ordered := append([]cache.FunctionVariant(nil), variants...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return variantRank(ordered[i], mode) < variantRank(ordered[j], mode)
	})
	return ordered[0], true
}

func variantRank(v cache.FunctionVariant, mode Mode) int {
	model := strings.TrimSpace(v.SourceModel)
	id := strings.TrimSpace(v.SourceID)
	switch mode {
	case ModeSpecs:
		switch {
		case model == "specs" && id == "haxall40":
			return 0
		case model == "defs" && id == "coreDefs":
			return 1
		case model == "defs" && id == "haxall31":
			return 2
		default:
			return 10
		}
	case ModeAuto, ModeDefs:
		fallthrough
	default:
		switch {
		case model == "defs" && id == "coreDefs":
			return 0
		case model == "defs" && id == "haxall31":
			return 1
		case model == "specs" && id == "haxall40":
			return 2
		default:
			return 10
		}
	}
}

func variantSourceLabel(v cache.FunctionVariant) string {
	parts := []string{}
	if v.SourceID != "" {
		parts = append(parts, v.SourceID)
	}
	if v.SourceModel != "" || v.SourceVersion != "" {
		meta := strings.TrimSpace(strings.Join([]string{v.SourceModel, v.SourceVersion}, " "))
		if meta != "" {
			parts = append(parts, "("+meta+")")
		}
	}
	if len(parts) == 0 {
		return "bundled core"
	}
	return strings.Join(parts, " ")
}

func sortWorkspaceSymbols(symbols []WorkspaceSymbol, query string) {
	query = strings.ToLower(query)
	sort.Slice(symbols, func(i, j int) bool {
		in := strings.ToLower(symbols[i].Name)
		jn := strings.ToLower(symbols[j].Name)
		ip := query != "" && strings.HasPrefix(in, query)
		jp := query != "" && strings.HasPrefix(jn, query)
		if ip != jp {
			return ip
		}
		if in != jn {
			return in < jn
		}
		if symbols[i].ContainerName != symbols[j].ContainerName {
			return symbols[i].ContainerName < symbols[j].ContainerName
		}
		return symbols[i].Location.URI < symbols[j].Location.URI
	})
}

func annotateSymbols(symbols map[string]Symbol, sourceRoot string, origin SymbolOrigin) map[string]Symbol {
	annotated := make(map[string]Symbol, len(symbols))
	for name, symbol := range symbols {
		symbol.SourceRoot = sourceRoot
		symbol.Origin = origin
		annotated[name] = symbol
	}
	return annotated
}

func mergeDocumentSymbols(existing map[string][]DocumentSymbol, updates map[string][]DocumentSymbol) {
	for uri, docs := range updates {
		existing[uri] = docs
	}
}

func removeDocumentSymbols(existing map[string][]DocumentSymbol, files, keep map[string]map[string]Symbol) {
	for uri := range files {
		if _, ok := keep[uri]; ok {
			continue
		}
		delete(existing, uri)
	}
}

func scanRoot(root string, onFile func(uri string, symbols map[string]Symbol, docs []DocumentSymbol, syntax *xeto.Document), onArchive func(string, map[string]string)) {
	walkSourceFiles(root, func(path string) {
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			return
		}
		if strings.EqualFold(filepath.Ext(path), ".xetolib") {
			if entries, err := readArchive(path); err == nil {
				onArchive(path, entries)
			}
			return
		}
		uri := fileURI(path)
		symbols, docs, syntax := parseURIContent(uri, mustReadFile(path))
		onFile(uri, symbols, docs, syntax)
	})
}

func walkSourceFiles(root string, visit func(string)) {
	if root == "" {
		return
	}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil {
			return nil
		}
		if d.IsDir() {
			if relativeDepth(root, path) > maxScanDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if (d.Type().IsRegular() || d.Type()&os.ModeSymlink != 0) &&
			(strings.EqualFold(filepath.Ext(path), ".xetolib") || isSupportedSourcePath(path)) {
			visit(path)
		}
		return nil
	})
}

func normalizeScanRoots(roots []ScanRoot) []ScanRoot {
	seen := map[string]struct{}{}
	normalized := make([]ScanRoot, 0, len(roots))
	for _, root := range roots {
		path := normalizeRootPath(root.Path)
		if path == "" {
			continue
		}
		if _, exists := seen[path]; exists {
			continue
		}
		seen[path] = struct{}{}
		root.Path = path
		normalized = append(normalized, root)
	}
	return normalized
}

func relativeDepth(root string, current string) int {
	rel, err := filepath.Rel(root, current)
	if err != nil || rel == "." {
		return 0
	}
	return strings.Count(filepath.ToSlash(rel), "/") + 1
}

func isSupportedSourcePath(path string) bool {
	return strings.HasSuffix(path, ".fan") || strings.HasSuffix(path, ".trio") || strings.HasSuffix(path, ".axon") || strings.HasSuffix(path, ".xeto")
}

func (m *Manager) effectiveLocalModeLocked() Mode {
	if m.mode == ModeAuto {
		for _, symbols := range m.workspaceFileSymbols {
			for _, symbol := range symbols {
				if symbol.SourceID == "workspaceXetoFunc" {
					return ModeSpecs
				}
			}
		}
		return ModeDefs
	}
	return m.mode
}

func localSymbolRank(symbol Symbol, mode Mode) int {
	switch mode {
	case ModeSpecs:
		switch symbol.SourceID {
		case "workspaceDefs":
			return 0
		case "workspaceXetoFunc":
			return 1
		case "workspaceFantomAxon":
			return 2
		default:
			return 10
		}
	case ModeDefs:
		switch symbol.SourceID {
		case "workspaceDefs":
			return 0
		case "workspaceFantomAxon":
			return 1
		case "workspaceXetoFunc":
			return 9
		default:
			return 10
		}
	default:
		return 10
	}
}

func mustReadFile(path string) string {
	content, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(content)
}

func rootLabel(root ScanRoot) string {
	if root.Label != "" {
		return root.Label
	}
	return "externalPaths:" + root.Path
}

func workspaceRootLabel(root ScanRoot) string {
	if root.Label != "" {
		return root.Label
	}
	return "workspace"
}

func normalizeRootPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return filepath.Clean(abs)
}

func isUnderRoot(path string, root string) bool {
	if path == "" || root == "" {
		return false
	}
	path = filepath.Clean(path)
	root = filepath.Clean(root)
	if path == root {
		return true
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "")
}

func isUnderAnyRoot(path string, roots []ScanRoot) bool {
	for _, root := range roots {
		if isUnderRoot(path, root.Path) {
			return true
		}
	}
	return false
}

func fileURI(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	abs = filepath.ToSlash(abs)
	if !strings.HasPrefix(abs, "/") {
		abs = "/" + abs
	}
	return (&url.URL{Scheme: "file", Path: abs}).String()
}

func pathFromURI(uri string) string {
	uri = strings.TrimSpace(uri)
	if strings.HasPrefix(uri, "file://") {
		parsed, err := url.Parse(uri)
		if err == nil {
			trimmed := parsed.Path
			if parsed.Host != "" && parsed.Host != "localhost" {
				trimmed = "//" + parsed.Host + trimmed
			}
			if len(trimmed) >= 3 && trimmed[0] == '/' && trimmed[2] == ':' {
				return filepath.FromSlash(trimmed[1:])
			}
			return filepath.FromSlash(trimmed)
		}
		trimmed := strings.TrimPrefix(uri, "file://")
		if len(trimmed) >= 3 && trimmed[0] == '/' && trimmed[2] == ':' {
			return filepath.FromSlash(trimmed[1:])
		}
		return filepath.FromSlash(trimmed)
	}
	return uri
}

func normalizeSourceURI(uri string) string {
	if strings.HasPrefix(uri, "file://") {
		return fileURI(filepath.Clean(pathFromURI(uri)))
	}
	if parsed, err := url.Parse(uri); err == nil && parsed.Scheme == "axon-ext" && parsed.Host == "" && parsed.RawQuery == "" && parsed.Fragment == "" {
		parsed.OmitHost = true
		parsed.RawPath = ""
		return parsed.String()
	}
	return uri
}
