// Package graph ports the compiled graph layer of the LLM Wiki plugin
// (wiki_graph_extract.py, wiki_graph_lint.py, wiki_graph_query.py):
// ontology loading, node and edge construction from page frontmatter and
// wikilinks, JSONL and GraphML writers, graph lint, and graph queries.
package graph

import (
	"fmt"
	"strconv"
	"strings"
)

// Map is an insertion-ordered YAML mapping. Order matters: the upstream
// ontology iteration (derive_node_type) takes the first matching node
// type in file order.
type Map struct {
	keys   []string
	values map[string]any
}

// NewMap returns an empty ordered map.
func NewMap() *Map {
	return &Map{values: map[string]any{}}
}

// Set inserts or replaces a key, preserving first-insertion order.
func (m *Map) Set(key string, value any) {
	if _, ok := m.values[key]; !ok {
		m.keys = append(m.keys, key)
	}
	m.values[key] = value
}

// Get returns the value of key, or nil when absent.
func (m *Map) Get(key string) any {
	if m == nil {
		return nil
	}
	return m.values[key]
}

// Has reports whether key is present.
func (m *Map) Has(key string) bool {
	if m == nil {
		return false
	}
	_, ok := m.values[key]
	return ok
}

// Keys returns the keys in insertion order.
func (m *Map) Keys() []string {
	if m == nil {
		return nil
	}
	return m.keys
}

// Len returns the number of keys.
func (m *Map) Len() int {
	if m == nil {
		return 0
	}
	return len(m.keys)
}

// GetMap returns key's value as a *Map, or nil.
func (m *Map) GetMap(key string) *Map {
	v, _ := m.Get(key).(*Map)
	return v
}

// GetStr returns key's value as a string, or "" for anything else.
func (m *Map) GetStr(key string) string {
	s, _ := m.Get(key).(string)
	return s
}

// GetBool returns key's value as a bool.
func (m *Map) GetBool(key string) bool {
	b, _ := m.Get(key).(bool)
	return b
}

// GetList returns key's value as a list.
func (m *Map) GetList(key string) []any {
	l, _ := m.Get(key).([]any)
	return l
}

// StringList coerces a list value to []string; non-string items keep their
// textual form (Python's str() coercion in the graph scripts).
func StringList(value any) []string {
	items, _ := value.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, ToString(item))
	}
	return out
}

// ToString renders a scalar value the way Python's str() would for the
// types that appear in graph frontmatter.
func ToString(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		if v {
			return "True"
		}
		return "False"
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	default:
		return fmt.Sprintf("%v", v)
	}
}

// Unmarshal parses a practical subset of YAML: comments, nested maps by
// indentation, block and inline lists, plain and quoted scalars, booleans,
// integers, floats, null, and literal/folded block scalars (| and > with
// -, + chomping). It exists so the Go port stays dependency-free while
// accepting the same documents the upstream PyYAML-based scripts accept.
// Unsupported constructs return an error.
func Unmarshal(text string) (any, error) {
	p := &parser{lines: scanLines(text)}
	if len(p.lines) == 0 {
		return nil, nil
	}
	value, err := p.parseNode(p.lines[0].indent)
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.lines) {
		return nil, fmt.Errorf("yaml: unexpected content at line %d", p.lines[p.pos].number)
	}
	return value, nil
}

// UnmarshalMap parses text and requires the root to be a mapping (or an
// empty/comment-only document, which yields an empty map).
func UnmarshalMap(text string) (*Map, error) {
	lines := scanLines(text)
	hasContent := false
	for _, line := range lines {
		if !line.blank {
			hasContent = true
			break
		}
	}
	if !hasContent {
		return NewMap(), nil
	}
	value, err := Unmarshal(text)
	if err != nil {
		return nil, err
	}
	m, ok := value.(*Map)
	if !ok {
		return nil, fmt.Errorf("yaml: root is not a mapping")
	}
	return m, nil
}

type yLine struct {
	indent int
	raw    string // content after the indent, comments stripped, right-trimmed
	number int
	blank  bool
}

type parser struct {
	lines []yLine
	pos   int
}

func scanLines(text string) []yLine {
	var lines []yLine
	for i, raw := range strings.Split(text, "\n") {
		indent := 0
		for indent < len(raw) && raw[indent] == ' ' {
			indent++
		}
		content := stripComments(raw[indent:])
		content = strings.TrimRight(content, " \t\r")
		lines = append(lines, yLine{
			indent: indent,
			raw:    content,
			number: i + 1,
			blank:  strings.TrimSpace(content) == "",
		})
	}
	return lines
}

// stripComments removes a trailing comment: a '#' at the start of the
// content or preceded by whitespace, outside quotes.
func stripComments(s string) string {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t'):
			return s[:i]
		}
	}
	return s
}

func (p *parser) skipBlanks() {
	for p.pos < len(p.lines) && (p.lines[p.pos].blank) {
		p.pos++
	}
}

func (p *parser) parseNode(indent int) (any, error) {
	p.skipBlanks()
	if p.pos >= len(p.lines) || p.lines[p.pos].indent < indent {
		return nil, nil
	}
	line := p.lines[p.pos]
	if isDashLine(line.raw) {
		return p.parseList(indent)
	}
	return p.parseMap(indent)
}

func isDashLine(raw string) bool {
	return raw == "-" || (len(raw) > 1 && raw[0] == '-' && raw[1] == ' ')
}

func (p *parser) parseMap(indent int) (any, error) {
	result := NewMap()
	for {
		p.skipBlanks()
		if p.pos >= len(p.lines) {
			break
		}
		line := p.lines[p.pos]
		if line.indent < indent {
			break
		}
		if line.indent > indent {
			return nil, fmt.Errorf("yaml: unexpected indentation at line %d", line.number)
		}
		if isDashLine(line.raw) {
			return nil, fmt.Errorf("yaml: unexpected list item at line %d", line.number)
		}
		key, rest, err := splitKey(line.raw)
		if err != nil {
			return nil, fmt.Errorf("yaml: line %d: %v", line.number, err)
		}
		p.pos++
		switch {
		case rest == "":
			// Nested block or an empty (null) value.
			p.skipBlanks()
			if p.pos < len(p.lines) && p.lines[p.pos].indent > indent {
				nested, err := p.parseNode(p.lines[p.pos].indent)
				if err != nil {
					return nil, err
				}
				result.Set(key, nested)
			} else {
				result.Set(key, nil)
			}
		case isBlockScalarHeader(rest):
			value, err := p.parseBlockScalar(rest, indent)
			if err != nil {
				return nil, err
			}
			result.Set(key, value)
		default:
			value, err := parseScalarOrList(rest)
			if err != nil {
				return nil, fmt.Errorf("yaml: line %d: %v", line.number, err)
			}
			result.Set(key, value)
		}
	}
	return result, nil
}

func (p *parser) parseList(indent int) (any, error) {
	var items []any
	for {
		p.skipBlanks()
		if p.pos >= len(p.lines) {
			break
		}
		line := p.lines[p.pos]
		if line.indent != indent || !isDashLine(line.raw) {
			break
		}
		// Position of the content after "-".
		rest := line.raw[1:]
		spaces := 0
		for spaces < len(rest) && rest[spaces] == ' ' {
			spaces++
		}
		contentIndent := indent + 1 + spaces
		content := rest[spaces:]
		p.pos++
		if content == "" {
			p.skipBlanks()
			if p.pos < len(p.lines) && p.lines[p.pos].indent > indent {
				nested, err := p.parseNode(p.lines[p.pos].indent)
				if err != nil {
					return nil, err
				}
				items = append(items, nested)
			} else {
				items = append(items, nil)
			}
			continue
		}
		if isDashLine(content) {
			return nil, fmt.Errorf("yaml: line %d: nested inline list items are not supported", line.number)
		}
		if _, _, err := splitKey(content); err == nil {
			// A map item that starts on the dash line: re-anchor the line
			// at the content indent and parse a map from there.
			p.lines = append(p.lines, yLine{})
			copy(p.lines[p.pos+1:], p.lines[p.pos:])
			p.lines[p.pos] = yLine{indent: contentIndent, raw: content, number: line.number}
			item, err := p.parseMap(contentIndent)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
			continue
		}
		value, err := parseScalarOrList(content)
		if err != nil {
			return nil, fmt.Errorf("yaml: line %d: %v", line.number, err)
		}
		items = append(items, value)
	}
	return items, nil
}

// splitKey splits "key: value" outside quotes. It returns an error when
// the line has no key separator.
func splitKey(s string) (string, string, error) {
	var quote byte
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
		case c == ':' && depth == 0:
			if i+1 == len(s) || s[i+1] == ' ' {
				key := strings.TrimSpace(s[:i])
				rest := ""
				if i+1 < len(s) {
					rest = strings.TrimSpace(s[i+1:])
				}
				if key == "" {
					return "", "", fmt.Errorf("empty key")
				}
				if len(key) >= 2 && (key[0] == '"' || key[0] == '\'') && key[len(key)-1] == key[0] {
					key = key[1 : len(key)-1]
				}
				return key, rest, nil
			}
		}
	}
	return "", "", fmt.Errorf("not a key: value line")
}

func isBlockScalarHeader(rest string) bool {
	if rest == "" {
		return false
	}
	if rest[0] != '|' && rest[0] != '>' {
		return false
	}
	for i := 1; i < len(rest); i++ {
		if rest[i] != '-' && rest[i] != '+' && (rest[i] < '0' || rest[i] > '9') {
			return false
		}
	}
	return true
}

// parseBlockScalar consumes the lines indented deeper than the key and
// applies literal (|) or folded (>) semantics with -, + chomping.
func (p *parser) parseBlockScalar(header string, keyIndent int) (string, error) {
	literal := header[0] == '|'
	chomp := byte(0) // 0 clip, '-' strip, '+' keep
	for i := 1; i < len(header); i++ {
		if header[i] == '-' || header[i] == '+' {
			chomp = header[i]
		}
	}
	var lines []string
	var indents []int
	for p.pos < len(p.lines) {
		line := p.lines[p.pos]
		if line.blank && line.indent <= keyIndent {
			break
		}
		if line.indent <= keyIndent && !line.blank {
			break
		}
		if line.blank {
			lines = append(lines, "")
			indents = append(indents, 0)
		} else {
			lines = append(lines, line.raw)
			indents = append(indents, line.indent)
		}
		p.pos++
	}
	// Drop trailing blank lines for clip/strip; keep for '+'.
	end := len(lines)
	for end > 0 && lines[end-1] == "" {
		end--
	}
	if chomp == '+' {
		end = len(lines)
	}
	content := lines[:end]
	if len(content) == 0 {
		return "", nil
	}
	base := -1
	for _, indent := range indents[:len(content)] {
		if indent > 0 {
			base = indent
			break
		}
	}
	if base < 0 {
		base = keyIndent + 1
	}
	var out []string
	for _, line := range content {
		out = append(out, strings.TrimLeft(line, " "))
	}
	var text string
	if literal {
		text = strings.Join(out, "\n")
	} else {
		// Folded: join with spaces, blank lines become newlines.
		var folded []string
		for _, line := range out {
			if line == "" {
				folded = append(folded, "\n")
			} else {
				folded = append(folded, line)
			}
		}
		text = foldLines(folded)
	}
	if chomp == '-' {
		return text, nil
	}
	if text != "" || len(content) > 0 {
		text += "\n"
	}
	return text, nil
}

func foldLines(parts []string) string {
	var b strings.Builder
	for i, part := range parts {
		if i > 0 && part != "\n" && parts[i-1] != "\n" {
			b.WriteString(" ")
		}
		b.WriteString(part)
	}
	return b.String()
}

// parseScalarOrList parses a plain scalar or an inline [list].
func parseScalarOrList(s string) (any, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") {
		if !strings.HasSuffix(s, "]") {
			return nil, fmt.Errorf("unterminated inline list")
		}
		var items []any
		for _, part := range splitTopLevel(s[1 : len(s)-1]) {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			v, err := parseScalarOrList(part)
			if err != nil {
				return nil, err
			}
			items = append(items, v)
		}
		return items, nil
	}
	return parseScalar(s), nil
}

func parseScalar(s string) any {
	if len(s) >= 2 {
		if s[0] == '"' && s[len(s)-1] == '"' {
			inner := s[1 : len(s)-1]
			inner = strings.ReplaceAll(inner, `\"`, `"`)
			inner = strings.ReplaceAll(inner, `\\`, `\`)
			return inner
		}
		if s[0] == '\'' && s[len(s)-1] == '\'' {
			return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
		}
	}
	switch s {
	case "true", "True":
		return true
	case "false", "False":
		return false
	case "null", "Null", "~", "":
		return nil
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return v
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil && looksNumeric(s) {
		return v
	}
	return s
}

func looksNumeric(s string) bool {
	hasDigit := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			hasDigit = true
		case c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-':
		default:
			return false
		}
	}
	return hasDigit
}

// splitTopLevel splits on commas outside quotes and brackets.
func splitTopLevel(s string) []string {
	var parts []string
	var quote byte
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
		case c == ',' && depth == 0:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	parts = append(parts, s[start:])
	return parts
}
