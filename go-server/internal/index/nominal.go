package index

import (
	"net/url"
	"path"
	"sort"
	"strings"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/typeinfo"
	"github.com/mikeMelillo/axon-lsp/go-server/internal/xeto"
)

func (s Symbol) TypeRef(name string) typeinfo.Ref {
	if s.SourceModel == "defs" {
		// Legacy Trio inference describes intrinsic Axon categories, not names
		// declared in a Xeto library at the navigation URI.
		if strings.Contains(name, "::") {
			return typeinfo.Ref{Name: name}
		}
		return typeinfo.Builtin(name)
	}
	ref := typeinfo.Ref{Name: name}
	if s.Location != nil {
		ref.URI = s.Location.URI
	}
	return ref
}

func (m *Manager) TypeRelation(actual, expected typeinfo.Ref) typeinfo.Relation {
	m.mu.RLock()
	catalog := m.typeCatalog
	m.mu.RUnlock()
	actual.URI = normalizeSourceURI(actual.URI)
	expected.URI = normalizeSourceURI(expected.URI)
	return catalog.Relate(actual, expected)
}

func typeDocument(uri string, syntax *xeto.Document) typeinfo.Document {
	doc := syntax.Nominal(uri)
	if strings.HasSuffix(uri, "/lib.xeto") && !doc.Manifest {
		// An unfinished manifest still owns its library; it must not expose a
		// lower-priority copy while the user edits or removes its pragma.
		doc.Manifest, doc.Complete = true, false
	}
	return doc
}

func uriDirectory(uri string) string {
	if slash := strings.LastIndex(uri, "/"); slash >= 0 {
		return uri[:slash]
	}
	return ""
}

func (m *Manager) rebuildTypeCatalogLocked() {
	var libraries []typeinfo.Library
	if !m.ignoreBundledXetoCache {
		for _, lib := range m.bundledTypes {
			lib.Priority = 100000
			libraries = append(libraries, lib)
		}
	}
	for _, files := range []map[string]typeinfo.Document{m.workspaceFileTypes, m.externalFileTypes} {
		manifests := map[string]bool{}
		uris := make([]string, 0, len(files))
		for uri := range files {
			uris = append(uris, uri)
			if strings.HasSuffix(uri, "/lib.xeto") {
				manifests[uriDirectory(uri)] = true
			}
		}
		sort.Strings(uris)
		groups := map[string]*typeinfo.Library{}
		for _, uri := range uris {
			directory := uriDirectory(uri)
			root := directory
			named := false
			for parent := directory; parent != ""; parent = uriDirectory(parent) {
				if manifests[parent] {
					root, named = parent, true
					break
				}
			}
			lib := groups[root]
			if lib == nil {
				lib = &typeinfo.Library{Provider: root, Priority: m.typePriorityLocked(uri)}
				if named {
					parsed, _ := url.Parse(root)
					lib.Name = path.Base(parsed.Path)
					// Archives without a named library directory remain anonymous;
					// neither archive filenames nor URI hashes are library names.
					if strings.HasPrefix(root, "axon-ext:/xetolib/") && !strings.Contains(strings.TrimPrefix(root, "axon-ext:/xetolib/"), "/") {
						lib.Name = ""
					}
				}
				groups[root] = lib
			}
			lib.Documents = append(lib.Documents, files[uri])
		}
		roots := make([]string, 0, len(groups))
		for root := range groups {
			roots = append(roots, root)
		}
		sort.Strings(roots)
		for _, root := range roots {
			libraries = append(libraries, *groups[root])
		}
	}
	m.typeCatalog = typeinfo.NewCatalog(libraries)
	m.duplicateDiagnostics = make(map[string][]Diagnostic)
	m.typeCatalog.EachGroup(func(sites []typeinfo.SymbolSite) {
		if len(sites) < 2 || sites[0].Library == "" {
			return
		}
		for i, site := range sites {
			d := Diagnostic{Range: siteLocation(site).Range, Severity: 1, Message: "Duplicate declaration of " + site.Qualified()}
			for j, other := range sites {
				if i != j {
					d.RelatedInformation = append(d.RelatedInformation, RelatedInformation{Location: siteLocation(other), Message: "Other declaration of " + site.Qualified()})
				}
			}
			m.duplicateDiagnostics[site.URI] = append(m.duplicateDiagnostics[site.URI], d)
		}
	})
	for _, ds := range m.duplicateDiagnostics {
		sort.Slice(ds, func(i, j int) bool {
			a, b := ds[i].Range.Start, ds[j].Range.Start
			if a.Line != b.Line {
				return a.Line < b.Line
			}
			return a.Character < b.Character
		})
	}
}

// The published map and slices are immutable; rebuilds replace the snapshot.
func (m *Manager) DuplicateDiagnostics() map[string][]Diagnostic {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.duplicateDiagnostics
}

func (m *Manager) DuplicatesForURI(uri string) []Diagnostic {
	return m.DuplicateDiagnostics()[normalizeSourceURI(uri)]
}

func siteLocation(site typeinfo.SymbolSite) Location {
	return Location{URI: site.URI, Range: Range{Start: Position{site.Line, site.Column}, End: Position{site.Line, site.Column + len(site.Name)}}}
}

func (m *Manager) DataContext(uri string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.manifestContextLocked(normalizeSourceURI(uri))
}

func (m *Manager) manifestContextLocked(uri string) string {
	for dir := uriDirectory(uri); dir != ""; dir = uriDirectory(dir) {
		manifest := dir + "/lib.xeto"
		if m.workspaceFileTypes[manifest].Manifest || m.externalFileTypes[manifest].Manifest {
			return manifest
		}
	}
	return ""
}

func (m *Manager) EffectiveSlotGroups(uri, name string) map[string][]typeinfo.SymbolSlot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	spec, ok := m.typeCatalog.AuthoringSite(typeinfo.Ref{Name: name, URI: normalizeSourceURI(uri)})
	if !ok {
		return nil
	}
	return m.typeCatalog.SlotGroups(spec, false)
}

func (m *Manager) EffectiveSlots(uri, name string) []typeinfo.SymbolSlot {
	return uniqueSlots(m.EffectiveSlotGroups(uri, name))
}

func uniqueSlots(groups map[string][]typeinfo.SymbolSlot) []typeinfo.SymbolSlot {
	var slots []typeinfo.SymbolSlot
	for _, group := range groups {
		if len(group) == 1 {
			slots = append(slots, group[0])
		}
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].Name < slots[j].Name })
	return slots
}

func (m *Manager) HostDeclarations(uri string) ([]typeinfo.SymbolSite, []typeinfo.SymbolSlot) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	uri = normalizeSourceURI(uri)
	return m.typeCatalog.DocumentSites(uri), m.typeCatalog.DocumentSlots(uri)
}

func (m *Manager) MissingLibrary(name string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return !m.typeCatalog.HasLibrary(name)
}

func (m *Manager) MetadataCompletions(schema, prefix string, used map[string]bool, hasColon bool) CompletionList {
	items := []CompletionItem{}
	for _, slot := range m.EffectiveSlots("", schema) {
		if slot.Sealed || used[slot.Name] || !strings.HasPrefix(slot.Name, prefix) {
			continue
		}
		insert := slot.Name
		if !hasColon && strings.TrimSuffix(slot.Base, "?") != "Marker" {
			insert += ": "
		}
		items = append(items, CompletionItem{Label: slot.Name, InsertText: insert, Kind: 10, Detail: slot.Base, Documentation: slot.Doc})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return CompletionList{Items: items}
}

type Constraint struct {
	Kind     string
	Expected typeinfo.Ref
}

// SlotConstraint keeps the originating namespace of the type and its `of`
// operand, even when the slot is inherited by a spec in a different library.
func (m *Manager) SlotConstraint(slot typeinfo.SymbolSlot) Constraint {
	if slot.ComplexBase {
		return Constraint{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.typeCatalog
	uri := normalizeSourceURI(slot.ContractURI())
	ref := typeinfo.Ref{Name: slot.Base, URI: uri}
	base, ok := c.AuthoringSite(ref)
	if !ok {
		return Constraint{}
	}
	if query, found := c.AuthoringSite(typeinfo.Builtin("Query")); found && c.ExtendsSite(base, query) {
		target := typeinfo.Ref{Name: slot.Of, URI: normalizeSourceURI(slot.ConstraintURI())}
		if target.Name == "" {
			target = typeinfo.Ref{Name: base.Of, URI: base.URI}
		}
		return Constraint{Kind: "query", Expected: target}
	}
	if choice, found := c.AuthoringSite(typeinfo.Builtin("Choice")); found && c.ExtendsSite(base, choice) {
		return Constraint{Kind: "choice", Expected: ref}
	}
	return Constraint{}
}

func (m *Manager) ConstraintCompletions(uri string, constraint Constraint, prefix string, replace Range) CompletionList {
	m.mu.RLock()
	defer m.mu.RUnlock()
	items := []CompletionItem{}
	c := m.typeCatalog
	expected, ok := c.AuthoringSite(constraint.Expected)
	if !ok {
		return CompletionList{Items: items}
	}
	context := normalizeSourceURI(uri)
	namespace, leaf, qualified := strings.Cut(prefix, "::")
	if !qualified {
		leaf = prefix
	}
	c.EachGroup(func(sites []typeinfo.SymbolSite) {
		if len(sites) != 1 {
			return
		}
		site := sites[0]
		if site.Abstract || site.Function || !strings.HasPrefix(site.Name, leaf) {
			return
		}
		if qualified && site.Library != namespace {
			return
		}
		if !qualified && context != "" && !c.VisibleFrom(site, context) && !c.VisibleFrom(site, constraint.Expected.URI) && site.Library != expected.Library {
			return
		}
		if !c.ExtendsSite(site, expected) {
			return
		}
		if constraint.Kind == "choice" {
			// Choice taxonomies with no selectable markers are abstract in
			// the compiler even when they have no explicit <abstract> tag.
			groups := c.SlotGroups(site, false)
			selectable := len(groups) != 0
			for _, slots := range groups {
				if len(slots) != 1 || slots[0].Base != "Marker" {
					selectable = false
					break
				}
			}
			if !selectable {
				return
			}
		}
		label := site.Name
		visible, found := c.AuthoringSite(typeinfo.Ref{Name: site.Name, URI: context})
		if qualified || !found || visible != site {
			if site.Library == "" {
				return
			}
			label = site.Qualified()
		}
		filter := label
		if !qualified {
			filter = site.Name
		}
		items = append(items, CompletionItem{
			Label: label, Kind: 7, Detail: site.Qualified(), Documentation: site.Doc,
			FilterText: filter,
			TextEdit:   &CompletionEdit{Range: replace, NewText: label},
		})
	})
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return CompletionList{Items: items}
}

func slotLocation(slot typeinfo.SymbolSlot) Location {
	return siteLocation(typeinfo.SymbolSite{Site: slot.Site, URI: slot.URI, Library: slot.Library})
}

func (m *Manager) XetoSlotsAt(uri string, pos Position) []typeinfo.SymbolSlot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	uri = normalizeSourceURI(uri)
	for _, slot := range m.typeCatalog.DocumentSlots(uri) {
		loc := slotLocation(slot)
		if pos.Line != slot.Line || pos.Character < slot.Column || pos.Character > loc.Range.End.Character {
			continue
		}
		if owner, ok := m.typeCatalog.AuthoringSite(typeinfo.Ref{Name: slot.Owner, URI: uri}); ok && owner.URI == uri {
			inherited := m.typeCatalog.SlotGroups(owner, true)[slot.Name]
			if len(inherited) == 1 || len(inherited) > 1 && slot.Base == "" {
				return inherited
			}
		}
		return []typeinfo.SymbolSlot{slot}
	}
	return nil
}

func (m *Manager) SlotCompletions(uri, owner, prefix string, line int) CompletionList {
	m.mu.RLock()
	defer m.mu.RUnlock()
	uri = normalizeSourceURI(uri)
	declared := map[string]bool{}
	for _, slot := range m.typeCatalog.DocumentSlots(uri) {
		if slot.Owner == owner && slot.Line != line {
			declared[slot.Name] = true
		}
	}
	items := []CompletionItem{}
	if spec, ok := m.typeCatalog.AuthoringSite(typeinfo.Ref{Name: owner, URI: uri}); ok && spec.URI == uri {
		for _, slot := range uniqueSlots(m.typeCatalog.SlotGroups(spec, true)) {
			if declared[slot.Name] || !strings.HasPrefix(slot.Name, prefix) {
				continue
			}
			insert := slot.Name
			if slot.Base != "Marker" {
				insert += ": "
			}
			detail := slot.QualifiedOwner()
			if slot.Base != "" {
				detail = slot.Base + " · " + detail
			}
			items = append(items, CompletionItem{Label: slot.Name, InsertText: insert, Kind: 10, Detail: detail, Documentation: slot.Doc})
		}
	}
	return CompletionList{Items: items}
}

func siteKind(site typeinfo.SymbolSite) int {
	if site.Function {
		return symbolKindFunction
	}
	return 5 // LSP Class
}

func (m *Manager) XetoSites(uri, name string) []typeinfo.SymbolSite {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.typeCatalog.Sites(normalizeSourceURI(uri), name)
}

func (m *Manager) XetoDefinitions(uri, name string) []Location {
	var locs []Location
	for _, s := range m.XetoSites(uri, name) {
		locs = append(locs, siteLocation(s))
	}
	return locs
}

func (m *Manager) TypeCompletions(uri, prefix string) CompletionList {
	m.mu.RLock()
	defer m.mu.RUnlock()
	items := []CompletionItem{}
	m.typeCatalog.EachGroup(func(sites []typeinfo.SymbolSite) {
		s := sites[0]
		if s.Function {
			return
		}
		label := s.Name
		if ns, leaf, ok := strings.Cut(prefix, "::"); ok {
			if ns != s.Library || !strings.HasPrefix(label, leaf) {
				return
			}
		} else {
			if !strings.HasPrefix(label, prefix) {
				return
			}
			visible := m.typeCatalog.Sites(uri, label)
			if len(visible) != 1 || visible[0] != s {
				if s.Library == "" {
					return
				}
				label = s.Qualified()
			}
		}
		items = append(items, CompletionItem{Label: label, Kind: 7, Detail: s.Qualified(), Documentation: s.Doc})
	})
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return CompletionList{Items: items}
}

func (m *Manager) typePriorityLocked(uri string) int {
	_, archive := m.archiveOwners[uri]
	archiveRank := 0
	if archive {
		archiveRank = 1
	}
	path := m.sourcePathLocked(uri)
	for i, root := range m.extraRoots {
		if isUnderRoot(path, root.Path) && !isUnderAnyRoot(path, m.workspaceRoots) {
			return 100 + i*2 + archiveRank
		}
	}
	return archiveRank
}
