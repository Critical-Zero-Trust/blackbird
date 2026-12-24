package hatsedit

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// line is one line of the file without its line ending; eol is "\n", "\r\n" or "" (the
// last line of a file without a final newline).
type line struct {
	text []rune
	eol  string
}

type document struct {
	lines []line
	eol   string // the file's usual line ending, for inserted lines
	root  *yaml.Node
}

func splitLines(data []byte) ([]line, string) {
	var lines []line
	usual := ""
	s := string(data)
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			lines = append(lines, line{text: []rune(s)})
			break
		}
		txt, eol := s[:i], "\n"
		if strings.HasSuffix(txt, "\r") {
			txt, eol = txt[:len(txt)-1], "\r\n"
		}
		if usual == "" {
			usual = eol
		}
		lines = append(lines, line{text: []rune(txt), eol: eol})
		s = s[i+1:]
	}
	if usual == "" {
		usual = "\n"
	}
	return lines, usual
}

func (d *document) bytes() []byte {
	var b bytes.Buffer
	for _, l := range d.lines {
		b.WriteString(string(l.text))
		b.WriteString(l.eol)
	}
	return b.Bytes()
}

// lineBreakProblems lists the 1-based lines that hold a character YAML reads as a line
// break but that this package does not split on (a lone CR, NEL, LS, PS), and the
// lines whose indentation holds a tab.
func lineBreakProblems(data []byte) (breaks, tabs []int) {
	n := 1
	atStart := true
	for i := 0; i < len(data); {
		r, w := utf8.DecodeRune(data[i:])
		switch {
		case r == '\n':
			n++
			atStart = true
			i += w
			continue
		case r == '\r' && !(i+1 < len(data) && data[i+1] == '\n'):
			breaks = append(breaks, n)
		case r == 0x85 || r == 0x2028 || r == 0x2029:
			breaks = append(breaks, n)
		case r == '\t' && atStart:
			tabs = append(tabs, n)
		}
		if r != ' ' && r != '\t' {
			atStart = false
		}
		i += w
	}
	return uniq(breaks), uniq(tabs)
}

func uniq(a []int) []int {
	var out []int
	for _, x := range a {
		if len(out) == 0 || out[len(out)-1] != x {
			out = append(out, x)
		}
	}
	return out
}

// parseDoc parses data strictly with the loader, builds the line table and the node tree,
// and refuses the forms that cannot be edited line by line.
func parseDoc(data []byte) (*document, *hatsconfig.File, error) {
	if br, tabs := lineBreakProblems(data); len(br) > 0 {
		return nil, nil, unsafeAt("a line break other than LF or CRLF", br...)
	} else if len(tabs) > 0 {
		return nil, nil, unsafeAt("a tab in the indentation", tabs...)
	}
	f, err := hatsconfig.Parse(data)
	if err != nil {
		return nil, nil, &Error{Kind: ErrNotLoadable, Msg: err.Error()}
	}
	var top yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&top); err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, &Error{Kind: ErrNotLoadable, Msg: err.Error()}
	}
	if top.Kind != yaml.DocumentNode || len(top.Content) != 1 || top.Content[0].Kind != yaml.MappingNode {
		return nil, nil, errf(ErrNotLoadable, "the top level is not a mapping")
	}
	root := top.Content[0]
	var bad []int
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n.Anchor != "" || n.Kind == yaml.AliasNode {
			bad = append(bad, n.Line)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(root)
	if len(bad) > 0 {
		return nil, nil, unsafeAt("anchors and aliases are not edited", sortUniq(bad)...)
	}
	if root.Style&yaml.FlowStyle != 0 {
		return nil, nil, unsafeAt("the top level is in flow style ({...})", root.Line)
	}
	if dup := dupKey(root); dup > 0 {
		return nil, nil, unsafeAt("a key appears twice", dup)
	}
	lines, usual := splitLines(data)
	d := &document{lines: lines, eol: usual, root: root}
	if _, hv := mapGet(root, "hats"); hv != nil && hv.Kind == yaml.SequenceNode {
		for _, h := range hv.Content {
			if h.Kind == yaml.MappingNode {
				if dd := dupKey(h); dd > 0 {
					return nil, nil, unsafeAt("a key appears twice", dd)
				}
			}
		}
	}
	return d, f, nil
}

func sortUniq(a []int) []int {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
	return uniq(a)
}

// dupKey returns the line of the second occurrence of a key in mapping m, or 0.
func dupKey(m *yaml.Node) int {
	seen := map[string]bool{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		if seen[k.Value] {
			return k.Line
		}
		seen[k.Value] = true
	}
	return 0
}

func mapGet(m *yaml.Node, key string) (k, v *yaml.Node) {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

func (d *document) at(n *yaml.Node) ([]rune, bool) {
	if n.Line < 1 || n.Line > len(d.lines) {
		return nil, false
	}
	return d.lines[n.Line-1].text, true
}

func isSpace(r rune) bool { return r == ' ' }

// span is where a scalar value sits on its line.
type span struct {
	start, end int
	empty      bool // `key:` with no value; start is the position just after the colon
}

// valueSpan finds the text of the single-line scalar v, whose key is k, on the line it
// is on, and verifies that the text reads back as v's value. Anything else (a value on
// another line, a block scalar, a tag, a multi-line scalar, text after the value that
// is not a comment) is unsafe.
func (d *document) valueSpan(k, v *yaml.Node) (span, error) {
	bad := func(why string) (span, error) { return span{}, unsafeAt(why, k.Line) }
	if v.Kind != yaml.ScalarNode {
		return bad("the value of " + k.Value + " is not a single-line scalar")
	}
	if v.Style&(yaml.LiteralStyle|yaml.FoldedStyle|yaml.TaggedStyle|yaml.FlowStyle) != 0 {
		return bad("the value of " + k.Value + " uses a block scalar or a tag")
	}
	if k.Style != 0 {
		return bad("the key " + k.Value + " is quoted")
	}
	txt, ok := d.at(k)
	if !ok {
		return bad("the line of " + k.Value + " cannot be found")
	}
	kc := k.Column - 1
	kr := []rune(k.Value)
	if kc < 0 || kc+len(kr) >= len(txt) || string(txt[kc:kc+len(kr)]) != k.Value || txt[kc+len(kr)] != ':' {
		return bad("the key " + k.Value + " is not where it was expected")
	}
	colon := kc + len(kr)
	// `key:` and nothing (or only a comment) after the colon: a null value.
	if v.Tag == "!!null" && v.Value == "" {
		rest := txt[colon+1:]
		if t := strings.TrimLeft(string(rest), " "); t == "" || (len(rest) > 0 && rest[0] == ' ' && strings.HasPrefix(t, "#")) {
			return span{start: colon + 1, end: colon + 1, empty: true}, nil
		}
		return bad("the value of " + k.Value + " is not on its own line")
	}
	if v.Line != k.Line {
		return bad("the value of " + k.Value + " is not on the line of its key")
	}
	s := v.Column - 1
	if s <= colon || s >= len(txt) {
		return bad("the value of " + k.Value + " is not where it was expected")
	}
	var e int
	switch txt[s] {
	case '"':
		i := s + 1
		for ; i < len(txt); i++ {
			if txt[i] == '\\' {
				i++
				continue
			}
			if txt[i] == '"' {
				break
			}
		}
		if i >= len(txt) {
			return bad("the value of " + k.Value + " runs over more than one line")
		}
		e = i + 1
	case '\'':
		i := s + 1
		for ; i < len(txt); i++ {
			if txt[i] == '\'' {
				if i+1 < len(txt) && txt[i+1] == '\'' {
					i++
					continue
				}
				break
			}
		}
		if i >= len(txt) {
			return bad("the value of " + k.Value + " runs over more than one line")
		}
		e = i + 1
	default:
		e = len(txt)
		for i := s + 1; i < len(txt); i++ {
			if txt[i] == '#' && isSpace(txt[i-1]) {
				e = i
				break
			}
		}
		for e > s && isSpace(txt[e-1]) {
			e--
		}
	}
	if v.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
		rest := strings.TrimLeft(string(txt[e:]), " ")
		if rest != "" && !(len(txt) > e && txt[e] == ' ' && strings.HasPrefix(rest, "#")) {
			return bad("text follows the value of " + k.Value)
		}
		var got string
		if err := yaml.Unmarshal([]byte(string(txt[s:e])), &got); err != nil || got != v.Value {
			return bad("the value of " + k.Value + " is not what it was expected to be")
		}
	} else if string(txt[s:e]) != v.Value {
		return bad("the value of " + k.Value + " runs over more than one line")
	}
	return span{start: s, end: e}, nil
}

// setValue replaces the value of key k (value node v) with text, keeping everything
// else on the line, a trailing comment included.
func (d *document) setValue(k, v *yaml.Node, value string, alwaysQuote bool) error {
	sp, err := d.valueSpan(k, v)
	if err != nil {
		return err
	}
	l := &d.lines[k.Line-1]
	text := format(value, v.Style, alwaysQuote)
	if sp.empty {
		rest := string(l.text[sp.start:])
		l.text = []rune(string(l.text[:sp.start]) + " " + text + rest)
		return nil
	}
	l.text = []rune(string(l.text[:sp.start]) + text + string(l.text[sp.end:]))
	return nil
}

// insertAfter inserts the lines after line index idx (0-based). The inserted lines end
// as their neighbour does; if idx is the last line of a file with no final newline, the
// file still ends without one.
func (d *document) insertAfter(idx int, texts []string) {
	eol := d.lines[idx].eol
	last := false
	if eol == "" {
		eol = d.eol
		d.lines[idx].eol = eol
		last = true
	}
	ins := make([]line, len(texts))
	for i, t := range texts {
		ins[i] = line{text: []rune(t), eol: eol}
	}
	if last {
		ins[len(ins)-1].eol = ""
	}
	out := make([]line, 0, len(d.lines)+len(ins))
	out = append(out, d.lines[:idx+1]...)
	out = append(out, ins...)
	out = append(out, d.lines[idx+1:]...)
	d.lines = out
}

// endOfScalarLine returns the 0-based index of the line that holds the whole of the
// single-line scalar v of key k.
func (d *document) endOfScalarLine(k, v *yaml.Node) (int, error) {
	if _, err := d.valueSpan(k, v); err != nil {
		return 0, err
	}
	return k.Line - 1, nil
}
