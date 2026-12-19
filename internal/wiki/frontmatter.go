// Package wiki implements the core local-mode engine of the LLM Wiki
// plugin (https://github.com/praneybehl/llm-wiki-plugin): page collection,
// YAML-ish frontmatter parsing, wikilink resolution, section splitting, the
// BM25 index, and the incremental parse cache.
//
// The Go code deliberately mirrors the semantics of the bundled Python
// scripts in the original plugin (wiki_search.py, wiki_lint.py,
// wiki_stats.py, wiki_graph_*.py), including their quirks, so a wiki built
// by either toolkit behaves identically.
package wiki

import (
	"regexp"
	"strconv"
	"strings"
)

// FrontmatterRe mirrors FRONTMATTER_RE in the Python tooling: an opening
// delimiter line, metadata, a closing delimiter line.
var FrontmatterRe = regexp.MustCompile(`(?s)\A---\s*\n(.*?)\n---\s*\n`)

// WikilinkRe matches [[target]], [[target|alias]] and [[target#anchor]].
var WikilinkRe = regexp.MustCompile(`\[\[([^\]|]+)(?:\|[^\]]+)?\]\]`)

// HeadingRe matches an ATX heading line.
var HeadingRe = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*\s*$`)

// TokenRe is the lexical tokenizer: runs of ASCII letters and digits.
var TokenRe = regexp.MustCompile(`[a-z0-9]+`)

// kvRe matches a "key: value" frontmatter line.
var kvRe = regexp.MustCompile(`^([a-zA-Z_]+):\s*(.*)$`)

// Meta is parsed frontmatter: string scalars or lists of strings, matching
// the lightweight parser in wiki_search.py and wiki_lint.py.
type Meta map[string]any

// Str returns the scalar value of key, or "" when it is absent or a list.
func (m Meta) Str(key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// List returns the list value of key, or nil when it is absent or a scalar.
func (m Meta) List(key string) []string {
	switch v := m[key].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, _ := item.(string)
			out = append(out, s)
		}
		return out
	}
	return nil
}

// Normalize converts values that went through encoding/json (scalars stay
// strings, lists become []any) back to the string / []string shape.
func (m Meta) Normalize() {
	for k, v := range m {
		switch value := v.(type) {
		case []any:
			list := make([]string, 0, len(value))
			for _, item := range value {
				s, _ := item.(string)
				list = append(list, s)
			}
			m[k] = list
		case string:
			// keep as is
		default:
			if v != nil {
				m[k] = toString(value)
			}
		}
	}
}

func toString(v any) string {
	switch value := v.(type) {
	case string:
		return value
	case bool:
		if value {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(value, 'g', -1, 64)
	case nil:
		return ""
	default:
		return ""
	}
}

// ParseFrontmatter parses the YAML-ish frontmatter used by wiki pages.
// It returns the metadata, the body after the closing delimiter, and
// whether a frontmatter block was attempted but could not be parsed
// (the text starts with "---" but no well-formed closing line follows).
func ParseFrontmatter(text string) (Meta, string, bool) {
	if !strings.HasPrefix(text, "---") {
		return Meta{}, text, false
	}
	loc := FrontmatterRe.FindStringSubmatchIndex(text)
	if loc == nil {
		return Meta{}, text, true
	}
	fmText := text[loc[2]:loc[3]]
	body := text[loc[1]:]
	meta := Meta{}
	currentKey := ""
	for _, line := range strings.Split(fmText, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if kv := kvRe.FindStringSubmatch(line); kv != nil {
			key, value := kv[1], strings.TrimSpace(kv[2])
			if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
				var items []string
				for _, x := range strings.Split(value[1:len(value)-1], ",") {
					if strings.TrimSpace(x) == "" {
						continue
					}
					items = append(items, trimQuotes(strings.TrimSpace(x)))
				}
				meta[key] = items
			} else if value != "" {
				meta[key] = trimQuotes(value)
			} else {
				meta[key] = []string{}
				currentKey = key
			}
		} else if strings.HasPrefix(line, "  - ") && currentKey != "" {
			list, _ := meta[currentKey].([]string)
			meta[currentKey] = append(list, trimQuotes(strings.TrimSpace(line[4:])))
		}
	}
	return meta, body, false
}

// trimQuotes mirrors value.strip('"').strip("'") in the Python parser:
// remove every leading and trailing double quote, then every single quote.
func trimQuotes(s string) string {
	return strings.Trim(strings.Trim(s, `"`), `'`)
}

// Tokenize lowercases text and returns the runs of ASCII letters/digits.
func Tokenize(text string) []string {
	return TokenRe.FindAllString(strings.ToLower(text), -1)
}
