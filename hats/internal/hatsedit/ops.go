package hatsedit

import (
	"bytes"
	"reflect"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatsconfig"
)

// maxColorRunes bounds theme_color before the loader's own check sees it.
const maxColorRunes = 32

type step func(d *document) error

// transform applies steps to data and checks the outcome: the result must parse
// strictly, validate, and equal, field by field, the configuration the caller asked for
// (expect turns a copy of the current configuration into that). Nothing is returned
// unless every check passes. Pure: no file is touched.
func transform(data []byte, home string, expect func(*hatsconfig.File) error, steps ...step) ([]byte, *hatsconfig.File, error) {
	bom := data[:len(data)-len(stripBOM(data))]
	data = stripBOM(data)
	_, cur, err := parseDoc(data)
	if err != nil {
		return nil, nil, err
	}
	if err := cur.Validate(home); err != nil {
		return nil, nil, &Error{Kind: ErrNotLoadable, Msg: err.Error()}
	}
	want, err := hatsconfig.Parse(data)
	if err != nil {
		return nil, nil, &Error{Kind: ErrNotLoadable, Msg: err.Error()}
	}
	if err := expect(want); err != nil {
		return nil, nil, err
	}
	if err := want.Validate(home); err != nil {
		return nil, nil, &Error{Kind: ErrInvalid, Msg: err.Error()}
	}
	out := data
	for _, s := range steps {
		d, _, err := parseDoc(out)
		if err != nil {
			return nil, nil, err
		}
		if err := s(d); err != nil {
			return nil, nil, err
		}
		out = d.bytes()
	}
	if len(out)+len(bom) > hatsconfig.MaxConfigBytes {
		return nil, nil, errf(ErrInvalid, "the result would be larger than the %d bytes the configuration may have", hatsconfig.MaxConfigBytes)
	}
	got, err := hatsconfig.Parse(out)
	if err != nil {
		return nil, nil, &Error{Kind: ErrMismatch, Msg: err.Error()}
	}
	if !reflect.DeepEqual(got, want) {
		return nil, nil, errf(ErrMismatch, "the result differs from the intended configuration")
	}
	if err := got.Validate(home); err != nil {
		return nil, nil, &Error{Kind: ErrMismatch, Msg: err.Error()}
	}
	return append(append([]byte(nil), bom...), out...), want, nil
}

func stripBOM(b []byte) []byte { return bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")) }

func findHat(f *hatsconfig.File, name string) int {
	for i, h := range f.Hats {
		if h.Name == name {
			return i
		}
	}
	return -1
}

// ---- top-level keys

func stepSetTop(key, value, after string) step {
	return func(d *document) error {
		if k, v := mapGet(d.root, key); k != nil {
			return d.setValue(k, v, value, false)
		}
		ak, av := mapGet(d.root, after)
		if ak == nil {
			return errf(ErrNotLoadable, "%s is missing", after)
		}
		idx, err := d.endOfScalarLine(ak, av)
		if err != nil {
			return err
		}
		d.insertAfter(idx, []string{strings.Repeat(" ", ak.Column-1) + key + ": " + format(value, 0, false)})
		return nil
	}
}

// ---- hats

func (d *document) hatsSeq() (*yaml.Node, error) {
	hk, hv := mapGet(d.root, "hats")
	if hk == nil || hv.Kind != yaml.SequenceNode {
		return nil, errf(ErrNotLoadable, "hats is not a list")
	}
	if hv.Style&yaml.FlowStyle != 0 {
		return nil, unsafeAt("the hats list is in flow style ([...])", hk.Line)
	}
	return hv, nil
}

var insertAnchors = map[string][]string{
	"display_name": {"class", "name"},
	"theme_color":  {"display_name", "class", "name"},
}

func stepSetHatField(hat, key, value string, alwaysQuote bool) step {
	return func(d *document) error {
		seq, err := d.hatsSeq()
		if err != nil {
			return err
		}
		var item *yaml.Node
		for _, h := range seq.Content {
			if _, nv := mapGet(h, "name"); nv != nil && nv.Value == hat {
				item = h
				break
			}
		}
		if item == nil {
			return errf(ErrUnknownHat, "no hat named %q", hat)
		}
		if item.Kind != yaml.MappingNode || item.Style&yaml.FlowStyle != 0 {
			return unsafeAt("the hat "+hat+" is in flow style ({...})", item.Line)
		}
		if k, v := mapGet(item, key); k != nil {
			return d.setValue(k, v, value, alwaysQuote)
		}
		for _, a := range insertAnchors[key] {
			ak, av := mapGet(item, a)
			if ak == nil {
				continue
			}
			idx, err := d.endOfScalarLine(ak, av)
			if err != nil {
				return err
			}
			d.insertAfter(idx, []string{strings.Repeat(" ", ak.Column-1) + key + ": " + format(value, 0, alwaysQuote)})
			return nil
		}
		return unsafeAt("the hat "+hat+" has no line to put "+key+" after", item.Line)
	}
}

var dashPrefix = regexp.MustCompile(`^ *- +$`)

func hasBlockScalar(n *yaml.Node) bool {
	if n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return true
	}
	for _, c := range n.Content {
		if hasBlockScalar(c) {
			return true
		}
	}
	return false
}

func stepAddHat(h hatsconfig.Hat) step {
	return func(d *document) error {
		seq, err := d.hatsSeq()
		if err != nil {
			return err
		}
		if len(seq.Content) == 0 {
			return errf(ErrNotLoadable, "hats is empty")
		}
		last := seq.Content[len(seq.Content)-1]
		if last.Kind != yaml.MappingNode || last.Style&yaml.FlowStyle != 0 || len(last.Content) == 0 {
			return unsafeAt("the last hat is in flow style ({...})", last.Line)
		}
		if hasBlockScalar(last) {
			return unsafeAt("the last hat holds a block scalar (| or >)", last.Line)
		}
		fk := last.Content[0]
		txt, ok := d.at(fk)
		if !ok || fk.Column < 2 || fk.Column-1 > len(txt) {
			return unsafeAt("the last hat is not where it was expected", last.Line)
		}
		prefix := string(txt[:fk.Column-1])
		if !dashPrefix.MatchString(prefix) {
			return unsafeAt("the last hat does not start with '- ' on the line of its first key", last.Line)
		}
		dash := strings.IndexByte(prefix, '-')
		// The hat ends at the last line that is content or a comment indented deeper than
		// the dash (such a comment, e.g. a commented-out setting under the last key,
		// belongs to the hat). Blank lines and comments at the dash's depth or shallower
		// do not end it, but they do not extend it either unless deeper content or a
		// deeper comment follows them (then they sit between two lines of the hat). Only
		// content at the dash's depth or shallower ends it.
		end := fk.Line - 1
		for i := fk.Line; i < len(d.lines); i++ {
			t := d.lines[i].text
			s := strings.TrimLeft(string(t), " ")
			if s == "" {
				continue
			}
			deeper := len(t)-len([]rune(s)) > dash
			if strings.HasPrefix(s, "#") {
				if deeper {
					end = i
				}
				continue
			}
			if !deeper {
				break
			}
			end = i
		}
		sib := strings.Repeat(" ", len([]rune(prefix)))
		texts := []string{prefix + "name: " + format(h.Name, 0, false), sib + "class: " + format(h.Class, 0, false)}
		if h.DisplayName != "" {
			texts = append(texts, sib+"display_name: "+format(h.DisplayName, 0, false))
		}
		if h.ThemeColor != "" {
			texts = append(texts, sib+"theme_color: "+format(h.ThemeColor, 0, true))
		}
		d.insertAfter(end, texts)
		return nil
	}
}
