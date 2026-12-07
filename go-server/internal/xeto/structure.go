package xeto

// StructuralError describes a high-confidence brace error in host Xeto syntax.
type StructuralError struct {
	Line, Character, Length int
	Message                 string
}

func ValidateStructure(source string, includeMissing bool) []StructuralError {
	return ParseDocument(source).StructuralErrors(includeMissing)
}

// StructuralErrors preserves the existing brace-only diagnostic policy.
// During edits only extra braces are reported; missing ones wait for save.
func (d *Document) StructuralErrors(includeMissing bool) []StructuralError {
	errors := []StructuralError{}
	for _, i := range d.extra {
		if t := d.tokens[i]; t.text == "}" {
			line, col := d.Position(t.offset)
			errors = append(errors, StructuralError{line, col, 1, "Unexpected closing '}'"})
		}
	}
	if !includeMissing {
		return errors
	}
	anchors := map[int]Member{}
	for _, m := range d.Members {
		if m.Mixin && d.Text(m.Name) == "Funcs" && m.Body >= 0 {
			m.Name.Start = m.Range.Start
			anchors[m.Body] = m
			for _, f := range d.Blocks[m.Body].Members {
				if f.Body >= 0 && d.isFunc(f) {
					anchors[f.Body] = f
				}
			}
		}
	}
	for i, b := range d.Blocks {
		if b.Open != "{" || b.Closed || d.insideMetadata(b.Parent) {
			continue
		}
		line, col := d.Position(b.Range.Start)
		issue := StructuralError{line, col, 1, "Missing closing '}' for Xeto block"}
		if m, ok := anchors[i]; ok {
			issue.Line, issue.Character = d.Position(m.Name.Start)
			issue.Length = m.Name.End - m.Name.Start
			issue.Message = "Missing closing '}' for "
			if !m.Mixin {
				issue.Message += "function "
			}
			issue.Message += d.Text(m.Name)
		}
		errors = append(errors, issue)
	}
	return errors
}

func (d *Document) insideMetadata(parent int) bool {
	for parent >= 0 {
		if b := d.Blocks[parent]; b.Open == "<" {
			return true
		}
		parent = d.Blocks[parent].Parent
	}
	return false
}
