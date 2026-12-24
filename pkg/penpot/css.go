package penpot

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// bareUnits names the token types and the fields of composite tokens whose value is a number, with the unit a
// bare number gets. Penpot 2.18 exports the plural and "border" spellings.
var bareUnits = map[string]string{
	"border-width": "px", "offset-x": "px", "offset-y": "px", "blur": "px", "spread": "px",
	"border-radius": "px", "dimension": "px", "dimensions": "px", "sizing": "px", "spacing": "px", "stroke-width": "px",
	"font-size": "px", "font-sizes": "px", "letter-spacing": "px", "rotation": "deg",
	"number": "", "opacity": "", "font-weight": "", "font-weights": "", "line-height": "", "line-heights": "",
}

const operand = `(?:\{[^{}]+\}|-?(?:\d+\.?\d*|\.\d+)[a-z%]*)`

var (
	reference    = regexp.MustCompile(`\{([^{}]+)\}`)
	expression   = regexp.MustCompile(`^` + operand + `(?:\s*[-+*/]\s*` + operand + `)*$`)
	firstOperand = regexp.MustCompile(`^` + operand)
	nextOperand  = regexp.MustCompile(`^\s*([-+*/])\s*(` + operand + `)`)
	quoted       = regexp.MustCompile(`"[^"]*"|'[^']*'`)
	// nestedReference is a reference inside parentheses, such as "({a} + 1) * 2" or "rgba({a}, 0.5)".
	nestedReference = regexp.MustCompile(`\([^)]*\{`)
)

// CSS renders tokens as custom properties on :root, sorted by name. A token named "color.brand" becomes
// --color-brand, a reference becomes var(), arithmetic becomes calc(), and each field of a composite token gets
// its own property. When a name is listed more than once (Port.Tokens: no active set defines it) the first definition wins, as
// it does for aliases. Tokens that have no faithful CSS form are left out and listed in comments with the reason.
// The same tokens always give the same text.
func CSS(tokens []Token) string {
	b := cssBuilder{tokens: map[string]Token{}, done: map[string]bool{}, owner: map[string]string{}}
	sets := map[string][]string{}
	for _, t := range tokens {
		if _, listed := b.tokens[t.Name]; !listed {
			b.tokens[t.Name] = t
		}
		sets[t.Name] = append(sets[t.Name], fmt.Sprintf("%q", t.Set))
	}
	for _, name := range sortedKeys(b.tokens) {
		b.add(name)
		if len(sets[name]) > 1 {
			b.note("several definitions: %q is in the sets %s; the first one is used", name, strings.Join(sets[name], ", "))
		}
	}
	slices.Sort(b.lines)
	slices.Sort(b.notes)
	return ":root {\n" + strings.Join(b.lines, "") + "}\n" + strings.Join(b.notes, "")
}

type cssBuilder struct {
	tokens map[string]Token
	done   map[string]bool   // token name -> has its properties; false while it is being added
	owner  map[string]string // property -> token name
	lines  []string
	notes  []string
}

// note adds a comment; text from the design cannot end the comment or an enclosing style element.
func (b *cssBuilder) note(format string, args ...any) {
	text := strings.NewReplacer("*/", "* /", "</", "< /").Replace(fmt.Sprintf(format, args...))
	b.notes = append(b.notes, "/* "+text+" */\n")
}

// add writes the properties of a token once, after those it refers to, and reports whether it has any.
func (b *cssBuilder) add(name string) bool {
	if ok, seen := b.done[name]; seen {
		return ok
	}
	b.done[name] = false
	lines, err := b.declare(b.tokens[name])
	if err != nil {
		b.note("skipped: %q: %v", name, err)
		return false
	}
	b.lines = append(b.lines, lines...)
	b.done[name] = true
	return true
}

func (b *cssBuilder) declare(t Token) ([]string, error) {
	base := property(t.Name)
	if base == "" {
		return nil, fmt.Errorf("the name has no letter or digit")
	}
	values := map[string][2]string{base: {kebab(t.Type), t.Value}}
	if len(t.Fields) > 0 {
		clear(values)
		for field, raw := range t.Fields {
			values[base+"-"+kebab(field)] = [2]string{kebab(field), raw}
		}
	}
	var lines []string
	for _, prop := range sortedKeys(values) {
		value, err := b.value(values[prop][0], strings.TrimSpace(values[prop][1]))
		if err != nil {
			return nil, err
		}
		lines = append(lines, "  "+prop+": "+value+";\n")
	}
	// Only now: value may have added a token that t refers to, and that token may have taken a property of t.
	for _, prop := range sortedKeys(values) {
		if other, taken := b.owner[prop]; taken {
			return nil, fmt.Errorf("%s is already taken by %q", prop, other)
		}
	}
	for prop := range values {
		b.owner[prop] = t.Name
	}
	return lines, nil
}

// value turns one written value into CSS.
func (b *cssBuilder) value(kind, raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("it has no value")
	}
	if !plain(reference.ReplaceAllString(raw, "")) {
		return "", fmt.Errorf("the value is not plain CSS")
	}
	for _, ref := range reference.FindAllStringSubmatch(raw, -1) {
		if !b.referable(ref[1]) {
			return "", fmt.Errorf("it refers to %q, which has no property here", ref[1])
		}
	}
	unit, numeric := bareUnits[kind]
	switch {
	case numeric && expression.MatchString(raw):
		return variables(arithmetic(raw, unit)), nil
	case nestedReference.MatchString(raw), numeric && reference.MatchString(raw):
		return "", fmt.Errorf("the expression is not supported")
	}
	return variables(raw), nil
}

// referable reports whether a token has exactly one property that var() can name.
func (b *cssBuilder) referable(name string) bool {
	t, known := b.tokens[name]
	return known && len(t.Fields) == 0 && b.add(name)
}

func variables(s string) string {
	return reference.ReplaceAllStringFunc(s, func(ref string) string { return "var(" + property(ref) + ")" })
}

// arithmetic gives bare numbers their unit and wraps a calculation in calc(). In a product only one factor may
// carry a unit, so a term made of bare numbers gets it on the first one and any other term keeps them bare.
func arithmetic(raw, unit string) string {
	first := firstOperand.FindString(raw)
	parts, start, bare := []string{first}, 0, isBare(first)
	endTerm := func() {
		if bare {
			parts[start] += unit
		}
	}
	for rest := raw[len(first):]; rest != ""; {
		step := nextOperand.FindStringSubmatch(rest)
		rest = rest[len(step[0]):]
		if step[1] == "+" || step[1] == "-" {
			endTerm()
			start, bare = len(parts)+1, true
		}
		parts = append(parts, step[1], step[2])
		bare = bare && isBare(step[2])
	}
	endTerm()
	if len(parts) == 1 {
		return parts[0]
	}
	return "calc(" + strings.Join(parts, " ") + ")"
}

// isBare reports whether an operand is a number without a unit.
func isBare(operand string) bool {
	last := operand[len(operand)-1]
	return last == '.' || last >= '0' && last <= '9'
}

// plain reports whether a value stays inside its declaration: no delimiters, comments, escapes or line breaks,
// and balanced quotes and parentheses.
func plain(value string) bool {
	if strings.ContainsAny(value, ";{}<\\\r\n\f") || strings.Contains(value, "/*") || strings.Contains(value, "*/") {
		return false
	}
	value = quoted.ReplaceAllString(value, "")
	depth := 0
	for _, r := range value {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth < 0 {
			return false
		}
	}
	return depth == 0 && !strings.ContainsAny(value, `"'`)
}

// property is the custom property of a token name, or "" when the name has no letter or digit.
func property(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool {
		return r != '_' && r != '-' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	joined := strings.Trim(strings.Join(words, "-"), "-")
	if strings.Trim(joined, "-_") == "" {
		return ""
	}
	return "--" + joined
}

// kebab turns Penpot's camelCase keys into CSS spelling: "fontSize" is "font-size".
func kebab(key string) string {
	var sb strings.Builder
	for i, r := range key {
		if unicode.IsUpper(r) && i > 0 {
			sb.WriteByte('-')
		}
		sb.WriteRune(unicode.ToLower(r))
	}
	return sb.String()
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
