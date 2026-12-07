package xeto

import (
	"regexp"
	"strings"
)

var scaffoldHeader = regexp.MustCompile(`^\s*[A-Za-z_][A-Za-z0-9_]*\s*:\s*Func\s*$`)

// CanScaffoldFunc accepts only a fresh direct member of a +Funcs block.
func CanScaffoldFunc(prefix, suffix string) bool {
	start := strings.LastIndexByte(prefix, '\n') + 1
	if strings.TrimSpace(suffix) != "" || !scaffoldHeader.MatchString(prefix[start:]) {
		return false
	}
	d := ParseDocument(prefix)
	for _, m := range d.Members {
		if !m.Mixin || d.Text(m.Name) != "Funcs" || m.Body < 0 {
			continue
		}
		body := d.Blocks[m.Body]
		if body.Closed || len(body.Members) == 0 {
			continue
		}
		f := body.Members[len(body.Members)-1]
		return f.Name.Start >= start && d.isFunc(f)
	}
	return false
}
