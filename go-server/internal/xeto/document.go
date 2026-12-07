package xeto

import (
	"sort"
	"strings"
	"unicode/utf16"
)

// Range uses byte offsets into the original source, with an exclusive end.
type Range struct{ Start, End int }

// TypeExpression preserves the written operands and operators without resolving
// names or assigning inheritance semantics.
type TypeExpression struct {
	Range     Range
	Operands  []Range
	Operators []Range
	Optional  bool
}

// Member represents a named declaration, named dict entry, or bare marker.
// Body and Metadata refer to indices in Document.Blocks (-1 if absent).
type Member struct {
	Name, Range Range
	Value       Range // Scalar spelling; empty if no explicit scalar was written.
	Type        TypeExpression
	Body        int
	Metadata    []int
	Mixin       bool
	Instance    bool
	Marker      bool
	Global      bool
}

// Block retains balanced and unfinished blocks in source order.
type Block struct {
	Range    Range
	Open     string
	Parent   int
	Closed   bool
	Members  []Member
	Children []int

	first, last int
}

// Document is the shared, source-backed Xeto syntax model. Strings, comments,
// and heredocs are opaque to host structure. It is usable during editing,
// including when it contains unmatched delimiters or incomplete declarations.
type Document struct {
	Source  string
	Members []Member
	Blocks  []Block

	tokens   []syntaxToken
	parents  []int
	blockAt  map[int]int
	lines    []int
	comments []Range
	extra    []int
	complete bool
}

func ParseDocument(source string) *Document {
	d := &Document{Source: source, lines: []int{0}, blockAt: map[int]int{}}
	for i := range len(source) {
		if source[i] == '\n' {
			d.lines = append(d.lines, i+1)
		}
	}
	d.tokens, d.complete = scanTokens(source, func(start, end int) {
		d.comments = append(d.comments, Range{start, end})
	})
	d.parents = make([]int, len(d.tokens))
	current := -1
	for i, t := range d.tokens {
		d.parents[i] = current
		if t.quoted {
			continue
		}
		switch t.text {
		case "{", "<", "[", "(":
			d.blockAt[i] = len(d.Blocks)
			if current >= 0 {
				d.Blocks[current].Children = append(d.Blocks[current].Children, len(d.Blocks))
			}
			d.Blocks = append(d.Blocks, Block{Range: Range{t.offset, len(source)}, Open: t.text, Parent: current, first: i, last: len(d.tokens)})
			current = len(d.Blocks) - 1
		case "}", ">", "]", ")":
			match := current
			for match >= 0 && !matchingDelimiter(d.Blocks[match].Open, t.text) {
				match = d.Blocks[match].Parent
			}
			if match < 0 {
				d.complete = false
				d.extra = append(d.extra, i)
				continue
			}
			for current != match {
				d.complete = false
				b := &d.Blocks[current]
				b.Range.End, b.last, current = t.offset, i, b.Parent
			}
			b := &d.Blocks[match]
			b.Closed, b.Range.End, b.last, current = true, t.end(), i, b.Parent
		}
	}
	d.complete = d.complete && current < 0
	d.Members = d.members(-1, 0, len(d.tokens))
	for i := range d.Blocks {
		b := &d.Blocks[i]
		b.Members = d.members(i, b.first+1, b.last)
	}
	return d
}

func (t syntaxToken) end() int { return t.offset + len(t.text) }

func (d *Document) Text(r Range) string { return d.Source[r.Start:r.End] }

func (d *Document) CommentAt(line, column int) bool {
	pos, ok := hostOffset(d.Source, line, column)
	return ok && d.inComment(pos)
}

func (d *Document) inComment(pos int) bool {
	i := sort.Search(len(d.comments), func(i int) bool { return d.comments[i].End >= pos })
	if i >= len(d.comments) || d.comments[i].Start > pos {
		return false
	}
	r := d.comments[i]
	return pos < r.End || strings.HasPrefix(d.Text(r), "//") || !strings.HasSuffix(d.Text(r), "*/")
}

// prefix is a view over the scanned tokens, not a second parse of a truncated
// document. A cursor inside a string, heredoc or comment has no host prefix.
func (d *Document) prefix(pos int) ([]syntaxToken, bool) {
	n := sort.Search(len(d.tokens), func(i int) bool { return d.tokens[i].offset >= pos })
	if d.inComment(pos) {
		return d.tokens[:n], false
	}
	if n == 0 {
		return nil, true
	}
	last := d.tokens[n-1]
	if last.quoted && (last.end() > pos || !last.closed && last.end() == pos) {
		return d.tokens[:n-1], false
	}
	if last.end() > pos {
		prefix := append([]syntaxToken(nil), d.tokens[:n]...)
		prefix[n-1].text = d.Source[last.offset:pos]
		return prefix, true
	}
	return d.tokens[:n], true
}

func (d *Document) blockContaining(pos int) int {
	for i := len(d.Blocks) - 1; i >= 0; i-- {
		b := d.Blocks[i]
		if pos > b.Range.Start && (pos < b.Range.End || !b.Closed && pos == b.Range.End) {
			return i
		}
	}
	return -1
}

// BlockAt returns the innermost host block at a UTF-16 cursor position, or -1.
// Incomplete blocks retain their context through the end of the edit.
func (d *Document) BlockAt(line, column int) int {
	pos, ok := hostOffset(d.Source, line, column)
	if !ok {
		return -1
	}
	return d.blockContaining(pos)
}

// Position converts a byte offset into zero-based LSP line and UTF-16 column.
func (d *Document) Position(offset int) (line, column int) {
	line = sort.SearchInts(d.lines, offset+1) - 1
	return line, len(utf16.Encode([]rune(d.Source[d.lines[line]:offset])))
}

func (d *Document) members(parent, start, end int) []Member {
	var members []Member
	for i := start; i < end; i++ {
		t := d.tokens[i]
		if block, ok := d.blockAt[i]; ok {
			i = d.Blocks[block].last - 1
			if d.Blocks[block].Closed {
				i++
			}
			continue
		}
		prev := i - 1
		if prev >= start && d.tokens[prev].text != "," {
			line, _ := d.Position(d.tokens[prev].end())
			if line >= t.line {
				continue
			}
		}
		if d.parents[i] != parent || t.quoted {
			continue
		}
		name := i
		m := Member{Body: -1}
		if parent < 0 && t.text == "+" || parent >= 0 && t.text == "*" {
			m.Mixin, m.Global = t.text == "+", t.text == "*"
			name++
		}
		m.Instance = parent < 0 && strings.HasPrefix(t.text, "@") && len(t.text) > 1
		if name >= end || !(m.Instance || regexpSlotName.MatchString(d.tokens[name].text) || m.Mixin && identifierByte(d.tokens[name].text[0])) {
			continue
		}
		n := d.tokens[name]
		m.Name, m.Range = Range{n.offset, n.end()}, Range{t.offset, n.end()}
		if m.Instance {
			m.Name.Start++
		}
		j := name + 1
		if !m.Mixin {
			if j < end && d.tokens[j].text == ":" {
				m.Range.End = d.tokens[j].end()
				j++
			} else if parent >= 0 && (j == end || d.tokens[j].text == "," || d.tokens[j].text == "<" || d.tokens[j].line > n.line) {
				m.Marker = true
			} else {
				continue
			}
		}
		if !m.Marker && !m.Mixin {
			for j < end && !d.tokens[j].quoted && typeNameToken(d.tokens[j].text) && !(j+1 < end && d.tokens[j+1].text == ":") {
				v := d.tokens[j]
				m.Type.Operands = append(m.Type.Operands, Range{v.offset, v.end()})
				m.Range.End = v.end()
				j++
				if j >= end {
					break
				}
				op := d.tokens[j].text
				if op == "?" {
					m.Type.Optional = true
					m.Range.End = d.tokens[j].end()
					j++
					break
				}
				if op != "&" && op != "|" {
					break
				}
				m.Type.Operators = append(m.Type.Operators, Range{d.tokens[j].offset, d.tokens[j].end()})
				m.Range.End = d.tokens[j].end()
				j++
			}
			if len(m.Type.Operands) > 0 {
				m.Type.Range = Range{m.Type.Operands[0].Start, m.Range.End}
			}
		}
		for j < end {
			v := d.tokens[j]
			if m.Body >= 0 && (v.text != "<" || v.line > d.tokens[j-1].line) {
				break
			}
			if v.quoted || strings.HasPrefix(v.text, "@") && (j+1 >= end || d.tokens[j+1].text != ":") || digit(v.text[0]) || v.text[0] == '-' && len(v.text) > 1 && digit(v.text[1]) || v.line == n.line && (v.text == "true" || v.text == "false" || v.text == "null") {
				m.Value = Range{v.offset, v.end()}
				m.Range.End = v.end()
				j++
				continue
			}
			block, ok := d.blockAt[j]
			if !ok {
				break
			}
			b := d.Blocks[block]
			if b.Open == "<" {
				if parent >= 0 && b.first+3 < b.last && d.isAxonToken(b.first+3) {
					// A standalone Axon body in a Func block is not
					// metadata on the preceding parameter.
					break
				}
				m.Metadata = append(m.Metadata, block)
			} else if b.Open == "{" && !m.Marker {
				m.Body = block
			} else if (b.Open == "(" || b.Open == "[") && m.Type.Range.End > 0 && len(m.Metadata) == 0 && m.Value.End == 0 && m.Body < 0 {
				m.Type.Range.End = b.Range.End
			} else {
				break
			}
			m.Range.End = b.Range.End
			j = b.last
			if b.Closed {
				j++
			}
		}
		members = append(members, m)
		i = max(i, j-1)
	}
	return members
}

func (d *Document) leadingDoc(offset int) string {
	line, _ := d.Position(offset)
	var docs []string
	if strings.TrimSpace(d.Source[d.lines[line]:offset]) != "" {
		return ""
	}
	for i := line - 1; i >= 0; i-- {
		text := strings.TrimSpace(d.Source[d.lines[i]:d.lines[i+1]])
		if !strings.HasPrefix(text, "//") {
			break
		}
		start := d.lines[i] + strings.Index(d.Source[d.lines[i]:d.lines[i+1]], "//")
		match := sort.Search(len(d.comments), func(j int) bool { return d.comments[j].Start >= start })
		if match == len(d.comments) || d.comments[match].Start != start {
			break
		}
		docs = append(docs, strings.TrimSpace(text[2:]))
	}
	for i, j := 0, len(docs)-1; i < j; i, j = i+1, j-1 {
		docs[i], docs[j] = docs[j], docs[i]
	}
	return strings.Join(docs, "\n")
}
