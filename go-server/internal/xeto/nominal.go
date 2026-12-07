package xeto

import (
	"sort"
	"strconv"
	"strings"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/typeinfo"
)

// ParseNominalDocument reads named specs, simple bases, and direct slots.
// Strings, comments, nested slots and embedded Axon cannot declare these names.
// Unsupported or unfinished nominal headers are retained as incomplete.
func ParseNominalDocument(uri, content string) typeinfo.Document {
	return ParseDocument(content).Nominal(uri)
}

func typeNameToken(name string) bool {
	if typeinfo.SimpleName(name) {
		return true
	}
	// Retain paths such as LibType.slot even though the nominal catalog
	// only resolves simple specs. Library segments may themselves be dotted.
	namespace, leaf, qualified := strings.Cut(name, "::")
	if !qualified {
		leaf = namespace
	}
	first, tail, dotted := strings.Cut(leaf, ".")
	if !dotted || !typeinfo.SimpleName(first) || qualified && !typeinfo.SimpleName(namespace+"::"+first) {
		return false
	}
	for _, part := range strings.Split(tail, ".") {
		if !regexpSlotName.MatchString(part) {
			return false
		}
	}
	return true
}

func (d *Document) site(member Member, base string, function bool) typeinfo.Site {
	line, col := d.Position(member.Name.Start)
	site := typeinfo.Site{Name: d.Text(member.Name), Base: base, Doc: d.leadingDoc(member.Range.Start), Line: line, Column: col, Function: function}
	site.ComplexBase = len(member.Type.Operators) != 0
	for _, block := range member.Metadata {
		for _, meta := range d.Blocks[block].Members {
			switch d.Text(meta.Name) {
			case "abstract":
				site.Abstract = meta.Marker
			case "sealed":
				site.Sealed = meta.Marker
			case "of":
				if !meta.Type.Optional && len(meta.Type.Operators) == 0 && typeinfo.SimpleName(d.firstType(meta)) {
					site.Of = d.firstType(meta)
				}
			}
		}
	}
	return site
}

func (d *Document) firstType(m Member) string {
	if len(m.Type.Operands) == 0 {
		return ""
	}
	return d.Text(m.Type.Operands[0])
}

func (d *Document) isFunc(m Member) bool {
	return len(m.Type.Operators) == 0 && !m.Type.Optional && strings.TrimPrefix(d.firstType(m), "sys::") == "Func"
}

func (d *Document) Nominal(uri string) typeinfo.Document {
	doc := typeinfo.Document{URI: uri, Complete: d.complete}
	for _, m := range d.Members {
		name, base := d.Text(m.Name), d.firstType(m)
		if m.Mixin {
			if name == "Funcs" && m.Body >= 0 {
				for _, f := range d.Blocks[m.Body].Members {
					if d.isFunc(f) {
						doc.Sites = append(doc.Sites, d.site(f, "Func", true))
					}
				}
			}
			continue
		}
		if m.Instance {
			continue
		}
		if !typeinfo.SimpleName(name) {
			continue
		}
		complete := typeinfo.SimpleName(base) && len(m.Type.Operators) == 0 && !m.Type.Optional || name == "Obj" && base == "" && len(m.Metadata) > 0
		next := sort.Search(len(d.tokens), func(i int) bool { return d.tokens[i].offset >= m.Range.End })
		if next < len(d.tokens) && (d.tokens[next].text == "::" || d.tokens[next].text == "." || d.tokens[next].text == ":") {
			complete = false
		}
		doc.Types = append(doc.Types, typeinfo.Declaration{Name: name, Base: base, Complete: complete})
		site := d.site(m, base, false)
		site.ComplexBase = base != "" && !complete
		site.Intersection = d.intersection(m)
		doc.Sites = append(doc.Sites, site)
		if m.Body >= 0 {
			for _, slot := range d.Blocks[m.Body].Members {
				typ := d.firstType(slot)
				if slot.Type.Optional {
					typ += "?"
				}
				if slot.Marker {
					typ = "Marker"
				}
				doc.Slots = append(doc.Slots, typeinfo.Slot{Site: d.site(slot, typ, false), Owner: name, OwnerLine: site.Line})
			}
		}
	}
	manifest, dependencies, supported := d.ManifestDependencies()
	doc.Manifest = manifest
	doc.Complete = doc.Complete && supported
	for _, dep := range dependencies {
		doc.Dependencies = append(doc.Dependencies, dep.Name)
	}
	return doc
}

func (d *Document) intersection(m Member) string {
	if m.Type.Optional || len(m.Type.Operands) < 2 || len(m.Type.Operators) != len(m.Type.Operands)-1 {
		return ""
	}
	bases := make([]string, 0, len(m.Type.Operands))
	for _, op := range m.Type.Operators {
		if d.Text(op) != "&" {
			return ""
		}
	}
	for _, operand := range m.Type.Operands {
		name := d.Text(operand)
		if !typeinfo.SimpleName(name) {
			return ""
		}
		bases = append(bases, name)
	}
	return strings.Join(bases, "&")
}

// Dependency retains a literal library name and its value range for navigation
// and manifest diagnostics. Version constraints remain in the syntax tree.
type Dependency struct {
	Name  string
	Range Range
}

func (d *Document) ManifestDependencies() (manifest bool, dependencies []Dependency, supported bool) {
	supported = true
	for _, m := range d.Members {
		if m.Mixin || m.Instance || d.Text(m.Name) != "pragma" || d.firstType(m) != "Lib" {
			continue
		}
		manifest = true
		for _, idx := range m.Metadata {
			meta := d.Blocks[idx]
			supported = supported && meta.Closed
			for _, entry := range meta.Members {
				if d.Text(entry.Name) != "depends" {
					continue
				}
				if entry.Body < 0 {
					supported = false
					continue
				}
				body := d.Blocks[entry.Body]
				supported = supported && body.Closed
				records := body.Children
				if len(body.Members) > 0 {
					records = []int{entry.Body}
				}
				for _, record := range records {
					if d.Blocks[record].Open != "{" {
						supported = false
						continue
					}
					found := false
					for _, field := range d.Blocks[record].Members {
						if d.Text(field.Name) != "lib" {
							continue
						}
						name, err := strconv.Unquote(d.Text(field.Value))
						if err != nil || !typeinfo.SimpleName(name+"::Type") {
							supported = false
							continue
						}
						found = true
						dependencies = append(dependencies, Dependency{Name: name, Range: field.Value})
					}
					supported = supported && found
				}
			}
		}
	}
	return
}
