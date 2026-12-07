package xeto

import (
	"strings"
	"unicode/utf8"
)

// MetadataKey recognizes the key position in an angle-bracket metadata dict.
// Nested values, strings, comments and embedded code cannot start a key.
func (d *Document) MetadataKey(line, column int) (schema, prefix string, used map[string]bool, hasColon bool) {
	pos, ok := hostOffset(d.Source, line, column)
	if !ok {
		return
	}
	index := d.blockContaining(pos)
	if index < 0 || d.Blocks[index].Open != "<" {
		return
	}
	tokens, ok := d.prefix(pos)
	if !ok || len(tokens) == 0 {
		return
	}
	last := tokens[len(tokens)-1]
	start := pos
	if last.end() == pos && !last.quoted && regexpSlotName.MatchString(last.text) {
		prefix = last.text
		start = last.offset
		tokens = tokens[:len(tokens)-1]
	}
	if len(tokens) == 0 {
		return "", "", nil, false
	}
	last = tokens[len(tokens)-1]
	previousLine, _ := d.Position(last.end())
	b := d.Blocks[index]
	if last.offset < b.Range.Start || (last.offset != b.Range.Start && last.text != "," && (previousLine == line || last.text == ":")) {
		return "", "", nil, false
	}
	schema = "sys::Spec"
	for _, m := range d.Members {
		if d.Text(m.Name) == "pragma" && d.firstType(m) == "Lib" && containsBlock(m.Metadata, index) {
			schema = "sys::Lib"
			break
		}
	}
	used = map[string]bool{}
	for _, m := range b.Members {
		if m.Name.Start != start {
			used[d.Text(m.Name)] = true
			continue
		}
		rest := strings.TrimLeft(d.Source[m.Name.End:], " \t")
		hasColon = strings.HasPrefix(rest, ":")
	}
	return
}

// SlotPrefix recognizes a new direct slot on an otherwise empty line.
func (d *Document) SlotPrefix(line, column int) (owner, prefix string) {
	source := d.Source
	pos, ok := hostOffset(source, line, column)
	if !ok || d.inComment(pos) {
		return "", ""
	}
	start := strings.LastIndexByte(source[:pos], '\n') + 1
	rest, _, _ := strings.Cut(source[pos:], "\n")
	if rest = strings.TrimSpace(rest); rest != "" && !strings.HasPrefix(rest, "}") {
		return "", ""
	}
	prefix = strings.TrimSpace(source[start:pos])
	if prefix != "" && (!regexpSlotName.MatchString(prefix) || !strings.HasSuffix(source[:pos], prefix)) {
		return "", ""
	}
	tokens, ok := d.prefix(pos - len(prefix))
	if !ok || len(tokens) == 0 {
		return "", ""
	}
	last := tokens[len(tokens)-1].text
	if last == ":" || last == "&" || last == "|" {
		return "", ""
	}
	block := d.blockContaining(pos - len(prefix))
	if block < 0 {
		return "", ""
	}
	for _, m := range d.Members {
		if m.Body == block && !m.Mixin && !m.Instance && typeNameToken(d.Text(m.Name)) {
			return d.Text(m.Name), prefix
		}
	}
	return "", ""
}

// hostOffset converts a zero-based LSP position to the byte offsets used by
// the Xeto lexer, rejecting out-of-line and split-surrogate positions.
func hostOffset(source string, line, column int) (int, bool) {
	if line < 0 || column < 0 {
		return 0, false
	}
	offset := 0
	for ; line > 0; line-- {
		i := strings.IndexByte(source[offset:], '\n')
		if i < 0 {
			return 0, false
		}
		offset += i + 1
	}
	for column > 0 {
		if offset >= len(source) || source[offset] == '\n' {
			return 0, false
		}
		r, size := utf8.DecodeRuneInString(source[offset:])
		offset += size
		column--
		if r > 0xffff {
			column--
		}
	}
	return offset, column == 0
}

func (d *Document) NameAt(line, column int) string {
	source := d.Source
	pos, ok := hostOffset(source, line, column)
	if !ok || d.inComment(pos) {
		return ""
	}
	for _, t := range d.tokens {
		if t.offset > pos {
			break
		}
		if !t.quoted && len(t.text) > 0 && identifierByte(t.text[0]) && pos >= t.offset && pos <= t.offset+len(t.text) {
			return t.text
		}
	}
	return ""
}

// ReplacementRange covers the full name being edited, including its qualifier.
func (d *Document) ReplacementRange(line, column int, prefix string) Range {
	pos, ok := hostOffset(d.Source, line, column)
	if !ok {
		return Range{}
	}
	start := pos - len(prefix)
	end := pos
	for _, token := range d.tokens {
		if token.offset > start {
			break
		}
		if token.offset == start && !token.quoted && identifierByte(token.text[0]) && pos <= token.end() {
			end = token.end()
			break
		}
	}
	return Range{start, end}
}

// TypePrefix only offers types after a slot/base colon (including of:).
// Strings, comments and heredocs cannot supply a colon token.
func (d *Document) TypePrefix(line, column int) (string, bool) {
	source := d.Source
	pos, ok := hostOffset(source, line, column)
	if !ok {
		return "", false
	}
	tokens, complete := d.prefix(pos)
	if !complete || len(tokens) == 0 {
		return "", false
	}
	last := tokens[len(tokens)-1]
	prefix := ""
	if !last.quoted && identifierByte(last.text[0]) && last.offset+len(last.text) == pos {
		prefix = last.text
		tokens = tokens[:len(tokens)-1]
	}
	if len(tokens) < 2 {
		return "", false
	}
	colon := tokens[len(tokens)-1]
	if colon.text != ":" || strings.TrimSpace(source[colon.offset+1:pos-len(prefix)]) != "" {
		return "", false
	}
	return prefix, true
}
