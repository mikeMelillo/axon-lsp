package typeinfo

import "strings"

// AuthoringSite resolves a unique spec without requiring a complete ancestry.
// For bare imports, an unavailable library might also define the same name.
func (c *Catalog) AuthoringSite(ref Ref) (SymbolSite, bool) {
	name := strings.TrimSuffix(ref.Name, "?")
	if !SimpleName(name) {
		return SymbolSite{}, false
	}
	context := c.contexts[ref.URI]
	if context != nil && context.Name != "" {
		context = c.selectedLibrary(context.Name)
		if context == nil {
			return SymbolSite{}, false
		}
	}
	unique := func(sites []SymbolSite) (SymbolSite, bool) {
		if len(sites) == 1 && !sites[0].Function {
			return sites[0], true
		}
		return SymbolSite{}, false
	}
	if namespace, leaf, qualified := strings.Cut(name, "::"); qualified {
		if lib := c.selectedLibrary(namespace); lib != nil {
			return unique(lib.sites[leaf])
		}
		return SymbolSite{}, false
	}
	if context != nil {
		if local := context.sites[name]; len(local) != 0 {
			return unique(local)
		}
		if !context.complete {
			return SymbolSite{}, false
		}
		for _, dependency := range context.imports {
			if c.selectedLibrary(dependency) == nil {
				return SymbolSite{}, false
			}
		}
	}
	return unique(c.Sites(ref.URI, name))
}

func (c *Catalog) authoringBases(site SymbolSite) []SymbolSite {
	var names []string
	switch {
	case site.Intersection != "":
		names = strings.Split(site.Intersection, "&")
	case site.Base != "" && !site.ComplexBase:
		names = []string{site.Base}
	}
	var bases []SymbolSite
	for _, name := range names {
		if base, ok := c.AuthoringSite(Ref{Name: name, URI: site.URI}); ok {
			bases = append(bases, base)
		}
	}
	return bases
}

// ExtendsSite only follows declared edges, including individual intersection
// operands. Unions, unresolved edges, and structural fitting are not evidence.
func (c *Catalog) ExtendsSite(actual, expected SymbolSite) bool {
	pending := []SymbolSite{actual}
	visited := map[SymbolSite]bool{}
	for len(pending) != 0 && len(visited) < 128 {
		i := len(pending) - 1
		current := pending[i]
		pending = pending[:i]
		if current == expected {
			return true
		}
		if !visited[current] {
			visited[current] = true
			pending = append(pending, c.authoringBases(current)...)
		}
	}
	return false
}

// VisibleFrom includes the selected copy of the context library, sys, and
// explicitly declared dependencies. Anonymous specs are scoped to their directory.
func (c *Catalog) VisibleFrom(site SymbolSite, uri string) bool {
	if site.Library == "sys" {
		return true
	}
	context := c.contexts[uri]
	if context == nil {
		return false
	}
	if context.Name != "" {
		context = c.selectedLibrary(context.Name)
	}
	if context == nil {
		return false
	}
	if c.contexts[site.URI] == context {
		return true
	}
	for _, name := range context.imports {
		if name == site.Library {
			return true
		}
	}
	return false
}

// SlotGroups keeps distinct declarations from different intersection branches.
// A local declaration shadows both branches, and a diamond reaching the same
// declaration twice is one result. Only unambiguous groups can supply a type.
func (c *Catalog) SlotGroups(spec SymbolSite, inheritedOnly bool) map[string][]SymbolSlot {
	active := map[SymbolSite]bool{}
	memo := map[SymbolSite]map[string][]SymbolSlot{}
	budget := 128
	var walk func(SymbolSite, bool) map[string][]SymbolSlot
	walk = func(site SymbolSite, basesOnly bool) map[string][]SymbolSlot {
		if active[site] {
			return nil
		}
		if groups, ok := memo[site]; ok {
			return groups
		}
		if budget == 0 {
			return nil
		}
		budget--
		active[site] = true
		groups := map[string][]SymbolSlot{}
		for _, base := range c.authoringBases(site) {
			for name, slots := range walk(base, false) {
				for _, slot := range slots {
					found := false
					for _, existing := range groups[name] {
						if slot.URI == existing.URI && slot.Line == existing.Line && slot.Column == existing.Column {
							found = true
							break
						}
					}
					if !found {
						groups[name] = append(groups[name], slot)
					}
				}
			}
		}
		for name, slots := range groups {
			if len(slots) > 1 {
				groups[name] = c.mostSpecificSlots(slots)
			}
		}
		if !basesOnly {
			local := map[string][]SymbolSlot{}
			for _, slot := range c.DocumentSlots(site.URI) {
				if slot.Owner == site.Name && slot.OwnerLine == site.Line {
					local[slot.Name] = append(local[slot.Name], slot)
				}
			}
			for name, slots := range local {
				if len(slots) == 1 && len(groups[name]) == 1 && slots[0].Base == "" {
					// An untyped override (e.g. points: { ... }) still
					// has the inherited slot's declared value contract.
					slots[0].Base = groups[name][0].Base
					if slots[0].Of == "" {
						slots[0].Of = groups[name][0].Of
						slots[0].OfURI = groups[name][0].ConstraintURI()
					}
					slots[0].TypeURI = groups[name][0].ContractURI()
				}
				groups[name] = slots
			}
		}
		delete(active, site)
		memo[site] = groups
		return groups
	}
	return walk(spec, inheritedOnly)
}

// A branch's override also supersedes the shared ancestor when another branch
// still exposes that ancestor's original slot. Unrelated declarations remain
// alternatives rather than giving either branch ordinal precedence.
func (c *Catalog) mostSpecificSlots(slots []SymbolSlot) []SymbolSlot {
	owners := make([]SymbolSite, len(slots))
	known := make([]bool, len(slots))
	for i, slot := range slots {
		owners[i], known[i] = c.AuthoringSite(Ref{Name: slot.Owner, URI: slot.URI})
	}
	var result []SymbolSlot
	for i, slot := range slots {
		dominated := false
		for j, owner := range owners {
			if i != j && known[i] && known[j] && owner != owners[i] &&
				c.ExtendsSite(owner, owners[i]) && !c.ExtendsSite(owners[i], owner) {
				dominated = true
				break
			}
		}
		if !dominated {
			result = append(result, slot)
		}
	}
	return result
}
