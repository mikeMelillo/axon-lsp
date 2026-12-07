package xeto

import (
	"regexp"
	"sort"
	"strings"

	"github.com/mikeMelillo/axon-lsp/go-server/internal/typeinfo"
)

// A data dict introduces an instance, never a spec. Parent and Field retain
// the path to untyped nested dicts so the catalog can supply their slot types.
type DataDict struct {
	Type, Field   string
	Of            string
	Spec          bool // Root named declaration in a library document.
	Parent        int
	Line, EndLine int
	Fields        []typeinfo.Site
	Selection     typeinfo.Site
}

type HostWord struct {
	Name         string
	Line, Column int
	DocRef       bool
}

type HostDocument struct {
	Dicts       []DataDict
	Words       []HostWord
	syntax      *Document
	blockToDict map[int]int
}

var docLink = regexp.MustCompile(`\[([A-Za-z][A-Za-z0-9_.:]*)\]`)

func (d *Document) Host() HostDocument {
	doc := HostDocument{syntax: d, blockToDict: map[int]int{}}
	for _, comment := range d.comments {
		text := d.Text(comment)
		if !strings.HasPrefix(text, "//") {
			continue
		}
		for _, match := range docLink.FindAllStringSubmatchIndex(text, -1) {
			line, col := d.Position(comment.Start + match[2])
			doc.Words = append(doc.Words, HostWord{text[match[2]:match[3]], line, col, true})
		}
	}
	for _, t := range d.tokens {
		if !t.quoted && identifierByte(t.text[0]) {
			line, col := d.Position(t.offset)
			doc.Words = append(doc.Words, HostWord{t.text, line, col, false})
		}
	}
	sort.Slice(doc.Words, func(i, j int) bool {
		a, b := doc.Words[i], doc.Words[j]
		if a.Line == b.Line {
			return a.Column < b.Column
		}
		return a.Line < b.Line
	})
	owners := map[int]Member{}
	for _, m := range d.Members {
		if m.Body >= 0 {
			owners[m.Body] = m
		}
	}
	for i, b := range d.Blocks {
		for _, m := range b.Members {
			if m.Body >= 0 {
				owners[m.Body] = m
			}
		}
		if b.Open != "{" {
			continue
		}
		t := d.tokens[b.first]
		close := b.Range.End
		if b.Closed {
			close = d.tokens[b.last].offset
		}
		line, col := d.Position(t.offset)
		endLine, _ := d.Position(close)
		node := DataDict{Parent: -1, Line: line, EndLine: endLine, Selection: typeinfo.Site{Name: t.text, Line: line, Column: col}}
		if index, ok := doc.blockToDict[b.Parent]; ok {
			node.Parent = index
		}
		if m, ok := owners[i]; ok {
			node.Type = d.firstType(m)
			node.Field = d.Text(m.Name)
			node.Selection = d.site(m, "", false)
			node.Of = node.Selection.Of
			node.Spec = b.Parent < 0 && !m.Instance && !m.Mixin && typeinfo.SimpleName(node.Field)
		} else if b.first > 0 && typeNameToken(d.tokens[b.first-1].text) {
			typ := d.tokens[b.first-1]
			node.Type = typ.text
			line, col = d.Position(typ.offset)
			node.Selection = typeinfo.Site{Name: typ.text, Line: line, Column: col}
		}
		for _, m := range b.Members {
			node.Fields = append(node.Fields, d.site(m, "", false))
		}
		doc.blockToDict[i] = len(doc.Dicts)
		doc.Dicts = append(doc.Dicts, node)
	}
	return doc
}

// DataCursor returns the innermost dict and a field prefix only at member
// boundaries. A comment, string, or unfinished value cannot request slots.
func (d HostDocument) DataCursor(line, col int) (dict int, prefix string, member bool) {
	source := d.syntax.Source
	pos, ok := hostOffset(source, line, col)
	if !ok {
		return -1, "", false
	}
	dict = -1
	if block := d.syntax.blockContaining(pos); block >= 0 {
		if index, ok := d.blockToDict[block]; ok {
			dict = index
		} else {
			return -1, "", false
		}
	}
	tokens, complete := d.syntax.prefix(pos)
	if !complete {
		return dict, "", false
	}
	if len(tokens) == 0 {
		return dict, "", strings.TrimSpace(source[strings.LastIndexByte(source[:pos], '\n')+1:pos]) == ""
	}
	last := tokens[len(tokens)-1]
	if !last.quoted && identifierByte(last.text[0]) && last.offset+len(last.text) == pos {
		prefix = last.text
		tokens = tokens[:len(tokens)-1]
		if len(tokens) == 0 {
			return dict, prefix, true
		}
		last = tokens[len(tokens)-1]
	}
	gap := source[last.offset+len(last.text) : pos-len(prefix)]
	if nl := strings.LastIndexByte(gap, '\n'); nl >= 0 {
		gap = gap[nl+1:]
	}
	if strings.TrimSpace(gap) != "" {
		return dict, prefix, false
	}
	return dict, prefix, last.text == "{" || last.text == "," || (last.line < line && last.text != ":")
}

// ValueField identifies the slot immediately before a value-position cursor.
func (d *Document) ValueField(line, column int) (field, prefix string, quoted bool) {
	source := d.Source
	pos, ok := hostOffset(source, line, column)
	if !ok {
		return
	}
	tokens, complete := d.prefix(pos)
	if len(tokens) < 2 {
		return
	}
	last := tokens[len(tokens)-1]
	if complete && !last.quoted && identifierByte(last.text[0]) && last.offset+len(last.text) == pos {
		prefix = last.text
		tokens = tokens[:len(tokens)-1]
	}
	if len(tokens) < 2 {
		return "", "", false
	}
	colon := tokens[len(tokens)-1]
	if colon.text != ":" {
		return "", "", false
	}
	remainder := strings.TrimLeft(source[colon.offset+1:pos], " \t")
	if !complete && strings.HasPrefix(remainder, "\"") && !strings.ContainsAny(remainder[1:], "\"\n") {
		prefix = remainder[1:]
		quoted = true
	} else if remainder != prefix {
		return "", "", false
	}
	return tokens[len(tokens)-2].text, prefix, quoted
}
