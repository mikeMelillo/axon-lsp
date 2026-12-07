package typeinfo

import "strings"

// Site retains each occurrence (including duplicates) independently of whether
// its base is supported by the nominal type checker.
type Site struct {
	Name         string `json:"name"`
	Base         string `json:"base,omitempty"`
	Doc          string `json:"doc,omitempty"`
	Line         int    `json:"line"`
	Column       int    `json:"column"`
	Function     bool   `json:"function,omitempty"`
	ComplexBase  bool   `json:"complexBase,omitempty"`
	Intersection string `json:"intersection,omitempty"` // Resolvable operands separated by &.
	Abstract     bool   `json:"abstract,omitempty"`
	Sealed       bool   `json:"sealed,omitempty"`
	Of           string `json:"of,omitempty"`
}

type Slot struct {
	Site
	Owner     string `json:"owner"`
	OwnerLine int    `json:"ownerLine"`
	TypeURI   string `json:"-"` // Context of an inherited type.
	OfURI     string `json:"-"` // Context of an inherited `of` constraint.
}

func (s SymbolSlot) ContractURI() string {
	if s.TypeURI != "" {
		return s.TypeURI
	}
	return s.URI
}

func (s SymbolSlot) ConstraintURI() string {
	if s.OfURI != "" {
		return s.OfURI
	}
	return s.URI
}

type SymbolSlot struct {
	Slot
	URI, Library string
}

func (s SymbolSlot) QualifiedOwner() string {
	if s.Library == "" {
		return s.Owner
	}
	return s.Library + "::" + s.Owner
}

func (c *Catalog) DocumentSlots(uri string) []SymbolSlot {
	var result []SymbolSlot
	if lib := c.contexts[uri]; lib != nil {
		for _, doc := range lib.Documents {
			if doc.URI == uri {
				for _, slot := range doc.Slots {
					result = append(result, SymbolSlot{slot, uri, lib.Name})
				}
				break
			}
		}
	}
	return result
}

type SymbolSite struct {
	Site
	URI, Library string
}

func (s SymbolSite) Qualified() string {
	if s.Library == "" {
		return s.Name
	}
	return s.Library + "::" + s.Name
}

func (c *Catalog) DocumentSites(uri string) []SymbolSite {
	var result []SymbolSite
	if lib := c.contexts[uri]; lib != nil {
		for _, doc := range lib.Documents {
			if doc.URI == uri {
				for _, site := range doc.Sites {
					result = append(result, SymbolSite{site, uri, lib.Name})
				}
				break
			}
		}
	}
	return result
}

// NamedFunction reports whether the location belongs to a library declaration,
// including a superseded copy. These are enumerated by library identity, not
// a second time from the Axon simple-name function map.
func (c *Catalog) NamedFunction(uri, name string) bool {
	if lib := c.contexts[uri]; lib != nil && lib.Name != "" {
		for _, s := range lib.sites[name] {
			if s.URI == uri && s.Function {
				return true
			}
		}
	}
	return false
}

// EachGroup visits declarations with the same identity in one selected copy.
func (c *Catalog) EachGroup(visit func([]SymbolSite)) {
	seen := map[*library]bool{}
	for _, lib := range c.contexts {
		if seen[lib] || lib.Name != "" && c.selectedLibrary(lib.Name) != lib {
			continue
		}
		seen[lib] = true
		for _, sites := range lib.sites {
			visit(sites)
		}
	}
}

// Sites resolves navigation in the source library and its literal imports.
// Unlike type inference, navigation preserves duplicates as alternative targets.
func (c *Catalog) Sites(uri, name string) []SymbolSite {
	if ns, leaf, ok := strings.Cut(name, "::"); ok {
		if lib := c.selectedLibrary(ns); lib != nil {
			return lib.sites[leaf]
		}
		return nil
	}
	imports := []string{"sys"}
	if lib := c.contexts[uri]; lib != nil {
		if lib.Name != "" {
			lib = c.selectedLibrary(lib.Name)
		}
		if lib == nil {
			return nil
		}
		if sites := lib.sites[name]; len(sites) > 0 {
			return sites
		}
		imports = append(imports, lib.imports...)
	}
	var result []SymbolSite
	seen := map[string]bool{}
	for _, ns := range imports {
		if lib := c.selectedLibrary(ns); !seen[ns] && lib != nil {
			result = append(result, lib.sites[name]...)
		}
		seen[ns] = true
	}
	return result
}
