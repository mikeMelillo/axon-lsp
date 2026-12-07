package xeto

import "strings"

type syntaxToken struct {
	text    string
	line    int
	quoted  bool
	offset  int
	heredoc bool
	closed  bool
}

func matchingDelimiter(open, close string) bool {
	return open == "{" && close == "}" || open == "<" && close == ">" || open == "[" && close == "]" || open == "(" && close == ")"
}

// This small Xeto lexical scan is intentionally independent of the Axon lexer:
// Xeto --- blocks and multiline strings must be opaque even when they contain
// Axon comments, braces, or text resembling a type declaration.
func scanTokens(source string, comment func(offset, end int)) ([]syntaxToken, bool) {
	var tokens []syntaxToken
	line := 0
	complete := true
	for i := 0; i < len(source); {
		start, startLine := i, line
		switch {
		case source[i] == '\n':
			line++
			i++
		case source[i] == ' ' || source[i] == '\t' || source[i] == '\r':
			i++
		case strings.HasPrefix(source[i:], "//"):
			for i < len(source) && source[i] != '\n' {
				i++
			}
			if comment != nil {
				comment(start, i)
			}
		case strings.HasPrefix(source[i:], "/*"):
			i += 2
			end := strings.Index(source[i:], "*/")
			if end < 0 {
				i = len(source)
				complete = false
			} else {
				line += strings.Count(source[i:i+end], "\n")
				i += end + 2
			}
			if comment != nil {
				comment(start, i)
			}
		case strings.HasPrefix(source[i:], "---"):
			for i < len(source) && source[i] == '-' {
				i++
			}
			axon := len(tokens) >= 2 && tokens[len(tokens)-2].text == "axon" && tokens[len(tokens)-1].text == ":"
			end := heredocEnd(source, i, source[start:i], axon)
			closed := end >= 0
			if !closed {
				complete = false
				end = len(source)
			}
			line += strings.Count(source[i:end], "\n")
			i = end
			tokens = append(tokens, syntaxToken{text: source[start:i], line: startLine, offset: start, quoted: true, heredoc: true, closed: closed})
		case source[i] == '"' || source[i] == '\'' || source[i] == '`':
			width := 1
			if strings.HasPrefix(source[i:], `"""`) {
				width = 3
			}
			delimiter := source[i : i+width]
			i += width
			closed := false
			for i < len(source) {
				ch := source[i]
				if ch == '\n' && width == 1 {
					break
				}
				if strings.HasPrefix(source[i:], delimiter) {
					i += width
					closed = true
					break
				}
				i++
				if ch == '\\' && i < len(source) {
					if source[i] == '\n' {
						line++
					}
					i++
				} else if ch == '\n' {
					line++
				}
			}
			if !closed {
				complete = false
			}
			tokens = append(tokens, syntaxToken{text: source[start:i], line: startLine, offset: start, quoted: true, closed: closed})
		case source[i] == '@':
			i++
			for i < len(source) {
				c := source[i]
				if identifierByte(c) || c == '.' || c == '~' || (c == '-' || c == ':') && i+1 < len(source) && (identifierByte(source[i+1]) || source[i+1] == '~' || source[i+1] == ':') {
					i++
					continue
				}
				break
			}
			tokens = append(tokens, syntaxToken{text: source[start:i], line: startLine, offset: start})
		case digit(source[i]) || source[i] == '-' && i+1 < len(source) && digit(source[i+1]):
			i++
			for i < len(source) && !strings.HasPrefix(source[i:], "//") && !strings.HasPrefix(source[i:], "/*") {
				c := source[i]
				if !identifierByte(c) && !strings.ContainsRune("-.$:/%", rune(c)) && c < 128 {
					break
				}
				i++
			}
			tokens = append(tokens, syntaxToken{text: source[start:i], line: startLine, offset: start})
		default:
			if identifierByte(source[i]) {
				i++
				for i < len(source) && (identifierByte(source[i]) || source[i] == '.' || strings.HasPrefix(source[i:], "::")) {
					if strings.HasPrefix(source[i:], "::") {
						i += 2
					} else {
						i++
					}
				}
			} else {
				i++
			}
			tokens = append(tokens, syntaxToken{text: source[start:i], line: startLine, offset: start})
		}
	}
	return tokens, complete
}

func identifierByte(ch byte) bool {
	return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || digit(ch) || ch == '_'
}

func digit(ch byte) bool { return ch >= '0' && ch <= '9' }

func heredocEnd(source string, start int, delimiter string, axon bool) int {
	for cursor := start; cursor < len(source); {
		at := strings.Index(source[cursor:], delimiter)
		if at < 0 {
			break
		}
		at += cursor
		end := at + len(delimiter)
		cursor = end
		if at > start && source[at-1] == '-' || end < len(source) && source[end] == '-' {
			continue
		}
		if axon {
			line := strings.LastIndexByte(source[:at], '\n') + 1
			rest, _, _ := strings.Cut(source[end:], "\n")
			rest = strings.TrimSpace(rest)
			if strings.TrimSpace(source[line:at]) != "" || rest != "" && !strings.ContainsRune(">,}])", rune(rest[0])) && !strings.HasPrefix(rest, "//") {
				continue
			}
		}
		return end
	}
	return -1
}
