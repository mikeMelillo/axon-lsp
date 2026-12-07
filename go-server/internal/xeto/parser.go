package xeto

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func ParseFile(path string) map[string]ParsedFunction {
	content, err := os.ReadFile(path)
	if err != nil {
		return map[string]ParsedFunction{}
	}
	return ParseURIContent(fileURI(path), string(content))
}

func fileURI(path string) string {
	return "file://" + filepath.ToSlash(path)
}

type EmbeddedAxonRegion struct {
	Text      string
	StartLine int
	EndLine   int
}

type ParsedFunction struct {
	Name          string
	Doc           string
	ArgsStr       string
	Params        []string
	ParamTypes    map[string]string
	ParamDefaults map[string]string
	ReturnType    string
	URI           string
	StartLine     int
	StartChar     int
	EndLine       int
	EndChar       int
	Embedded      *EmbeddedAxonRegion
}

// ParseSpecNames returns spec declarations from the shared host model.
func ParseSpecNames(content string) map[string]struct{} { return ParseDocument(content).SpecNames() }

func (d *Document) SpecNames() map[string]struct{} {
	names := map[string]struct{}{}
	for _, m := range d.Members {
		name := d.Text(m.Name)
		_, column := d.Position(m.Name.Start)
		if !m.Mixin && !m.Instance && column == 0 && typeNameToken(name) {
			names[name] = struct{}{}
		}
	}
	return names
}

func ParseURIContent(uri, content string) map[string]ParsedFunction {
	return ParseDocument(content).Functions(uri)
}

func (d *Document) Functions(uri string) map[string]ParsedFunction {
	found := map[string]ParsedFunction{}
	d.eachFunction(func(m Member) bool {
		fn := d.function(uri, m)
		found[fn.Name] = fn
		return true
	})
	return found
}

func (d *Document) eachFunction(visit func(Member) bool) {
	for _, m := range d.Members {
		if !m.Mixin || d.Text(m.Name) != "Funcs" || m.Body < 0 {
			continue
		}
		for _, f := range d.Blocks[m.Body].Members {
			if d.isFunc(f) && !visit(f) {
				return
			}
		}
	}
}

func (d *Document) function(uri string, f Member) ParsedFunction {
	name := d.Text(f.Name)
	line, col := d.Position(f.Name.Start)
	endLine, endCol := d.Position(f.Range.End)
	fn := ParsedFunction{Name: name, URI: uri, Doc: d.leadingDoc(f.Range.Start), StartLine: line, StartChar: col, EndLine: endLine, EndChar: endCol, ArgsStr: "()"}
	start := sort.Search(len(d.tokens), func(i int) bool { return d.tokens[i].offset >= f.Range.Start })
	for i := start; i < len(d.tokens); i++ {
		t := d.tokens[i]
		if t.offset >= f.Range.End {
			break
		}
		if d.isAxonToken(i) {
			meta := d.parents[i]
			if meta >= 0 && (d.Blocks[meta].Parent == f.Body && f.Body >= 0 || containsBlock(f.Metadata, meta)) {
				fn.Embedded = d.axonRegion(i)
				break
			}
		}
	}
	if f.Body < 0 {
		return fn
	}
	body := d.Blocks[f.Body]
	fn.Params = []string{}
	fn.ParamTypes = map[string]string{}
	fn.ParamDefaults = map[string]string{}
	// Read signature slots from members, skipping free-standing metadata.
	for _, m := range body.Members {
		if m.Marker {
			continue
		}
		d.addParameter(&fn, m)
	}
	if len(fn.Params) > 0 {
		labels := make([]string, 0, len(fn.Params))
		for _, name := range fn.Params {
			label := name + ": " + fn.ParamTypes[name]
			if value, ok := fn.ParamDefaults[name]; ok {
				label += " = " + value
			}
			labels = append(labels, label)
		}
		fn.ArgsStr = "(" + strings.Join(labels, ", ") + ")"
	}
	return fn
}

func containsBlock(blocks []int, index int) bool {
	for _, i := range blocks {
		if i == index {
			return true
		}
	}
	return false
}

func (d *Document) withoutComments(r Range) string {
	result := []byte(d.Text(r))
	for _, comment := range d.comments {
		for i := max(r.Start, comment.Start); i < min(r.End, comment.End); i++ {
			if result[i-r.Start] != '\n' {
				result[i-r.Start] = ' '
			}
		}
	}
	return string(result)
}

func FindEmbeddedAxonRegion(uri, content string, line, character int) (*ParsedFunction, *EmbeddedAxonRegion, bool) {
	return ParseDocument(content).EmbeddedAt(uri, line, character)
}

func (d *Document) EmbeddedAt(uri string, line, character int) (*ParsedFunction, *EmbeddedAxonRegion, bool) {
	if character < 0 || line <= 0 || line >= len(d.lines) {
		return nil, nil, false
	}
	offset := d.lines[line]
	i := sort.Search(len(d.tokens), func(i int) bool { return d.tokens[i].end() >= offset })
	if i == len(d.tokens) || !d.isAxonToken(i) {
		return nil, nil, false
	}
	region := d.axonRegion(i)
	if region == nil || line < region.StartLine || line > region.EndLine {
		return nil, nil, false
	}
	var owner *ParsedFunction
	d.eachFunction(func(f Member) bool {
		if offset < f.Range.Start || offset >= f.Range.End {
			return true
		}
		fn := d.function(uri, f)
		if fn.Embedded == nil || fn.Embedded.StartLine != region.StartLine {
			return true
		}
		owner = &fn
		return false
	})
	return owner, region, true
}

func (d *Document) isAxonToken(i int) bool {
	return i >= 2 && d.tokens[i].heredoc && d.tokens[i-2].text == "axon" && d.tokens[i-1].text == ":"
}

func (d *Document) axonRegion(i int) *EmbeddedAxonRegion {
	t := d.tokens[i]
	start := t.line + 1
	if start >= len(d.lines) {
		return nil
	}
	end, _ := d.Position(t.end())
	if t.closed {
		end--
	}
	if end < start {
		return nil
	}
	stop := t.end()
	if t.closed {
		stop = d.lines[end+1] - 1
	}
	return &EmbeddedAxonRegion{Text: d.Source[d.lines[start]:stop], StartLine: start, EndLine: end}
}

func (d *Document) addParameter(fn *ParsedFunction, member Member) {
	name := d.Text(member.Name)
	typeName := strings.TrimSpace(d.withoutComments(member.Type.Range))
	if member.Body >= 0 {
		body := d.withoutComments(d.Blocks[member.Body].Range)
		typeName = strings.TrimSpace(typeName + " " + body)
	}
	literalDefault := d.Text(member.Value)
	var axonDefault *string
	for _, idx := range member.Metadata {
		for _, meta := range d.Blocks[idx].Members {
			switch d.Text(meta.Name) {
			case "val":
				if literalDefault == "" {
					literalDefault = d.Text(meta.Value)
				}
			case "maybe":
				if meta.Marker && !strings.HasSuffix(typeName, "?") {
					typeName += "?"
				}
			case "axon":
				if decoded, err := strconv.Unquote(d.Text(meta.Value)); err == nil {
					axonDefault = &decoded
				}
			}
		}
	}
	if typeName == "" {
		return
	}

	if name == "returns" {
		fn.ReturnType = typeName
		return
	}
	fn.Params = append(fn.Params, name)
	fn.ParamTypes[name] = typeName
	if decoded, err := strconv.Unquote(literalDefault); literalDefault != "" && err == nil {
		// Normalize only known scalar encodings. Other defaults retain
		// their typed Xeto spelling for display; none are evaluated.
		text := typeName + " " + literalDefault
		switch strings.TrimPrefix(typeName, "sys::") {
		case "Bool":
			if decoded == "true" || decoded == "false" {
				text = decoded
			}
		case "Str":
			text = strconv.Quote(decoded)
		case "Number", "Int", "Float":
			text = typeName + " " + literalDefault
			if scalarNumberDefault.MatchString(decoded) {
				text = decoded
			}
		}
		fn.ParamDefaults[name] = text
	}
	if axonDefault != nil {
		fn.ParamDefaults[name] = *axonDefault
	}
}

var regexpSlotName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var scalarNumberDefault = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?$`)
