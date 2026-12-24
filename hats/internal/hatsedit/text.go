package hatsedit

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Critical-Zero-Trust/blackbird/hats/internal/hatshome"

	"gopkg.in/yaml.v3"
)

// MaxLabelRunes is the longest display_name that is accepted.
// It is stated once, in hatshome (a package that imports nothing of this project), and
// used by the hats page and by this package.
const MaxLabelRunes = hatshome.MaxLabelRunes

// checkText refuses a value that cannot be written on one YAML line as typed: invalid
// UTF-8, control characters, line breaks (including the Unicode ones YAML reads as
// breaks), the byte order mark and the two non-characters.
func checkText(field, s string, maxRunes int) error {
	if !utf8.ValidString(s) {
		return errf(ErrInvalid, "%s is not valid UTF-8", field)
	}
	n := 0
	rs := []rune(s)
	for i, r := range rs {
		n++
		switch {
		case unicode.IsControl(r), r == 0x2028, r == 0x2029, r == 0xFEFF, r == 0xFFFE, r == 0xFFFF:
			return errf(ErrInvalid, "%s must not contain control characters or line breaks", field)
		case r == 0x200D:
			// joins emoji: allowed between two emoji characters (a variation selector may sit before it)
			p, q := i-1, i+1
			for p >= 0 && rs[p] >= 0xFE00 && rs[p] <= 0xFE0F {
				p--
			}
			if p < 0 || q >= len(rs) || !emojiLike(rs[p]) || !emojiLike(rs[q]) {
				return errf(ErrInvalid, "%s must not contain a zero-width joiner outside an emoji sequence (U+200D)", field)
			}
		case r == 0x200C:
			if i == 0 || i+1 >= len(rs) || !unicode.IsLetter(rs[i-1]) || !unicode.IsLetter(rs[i+1]) {
				return errf(ErrInvalid, "%s must not contain a zero-width non-joiner outside a word (U+200C)", field)
			}
		case (r >= 0xFE00 && r <= 0xFE0F || r >= 0xE0100 && r <= 0xE01EF) && i == 0:
			return errf(ErrInvalid, "%s must not start with a variation selector", field)
		case invisible(r):
			return errf(ErrInvalid, "%s must not contain zero-width or text-direction characters (U+%04X)", field, r)
		}
	}
	if s != "" && strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) }) == "" {
		return errf(ErrInvalid, "%s must not be only spaces", field)
	}
	if maxRunes > 0 && n > maxRunes {
		return errf(ErrInvalid, "%s is longer than %d characters", field, maxRunes)
	}
	return nil
}

// invisible reports characters that make a label read differently from how it is stored:
// the Unicode categories control (Cc), format (Cf), line and paragraph separator (Zl,
// Zp), plus the default-ignorable characters that are not in those categories (Hangul
// fillers, the combining grapheme joiner, Mongolian variation selectors, U+2065). Two
// are allowed in context because ordinary text needs them: U+200D between two emoji
// (the check is done by the caller, which has the neighbours) and U+200C between two
// letters; variation selectors U+FE00-FE0F and U+E0100-E01EF are allowed after a
// character.
func invisible(r rune) bool {
	switch {
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF:
		return false
	case r == 0x115F, r == 0x1160, r == 0x3164, r == 0xFFA0, r == 0x034F, r == 0x2065, r >= 0x180B && r <= 0x180D:
		return true
	}
	return unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
}

// emojiLike is a rough test for a character that can be part of an emoji sequence.
func emojiLike(r rune) bool {
	switch {
	case r >= 0x1F000, r >= 0x2190 && r <= 0x2BFF, r == 0xA9, r == 0xAE, r == 0x203C, r == 0x2049, r == 0x2122, r == 0x2139, r == 0x3030, r == 0x303D, r == 0x3297, r == 0x3299:
		return true
	}
	return false
}

// CheckLabel returns nil if s is acceptable as a hat's display label: valid UTF-8, at most
// MaxLabelRunes characters, no control characters, line breaks, zero-width or
// text-direction characters. The hats page applies the same rule. It is a rule of this
// package only, not of the loader, so that existing files stay loadable.
func CheckLabel(s string) error { return checkText("display_name", s, MaxLabelRunes) }

// plainSafe says whether s can be written as a plain (unquoted) scalar and still read
// back as the same string: letters, digits, and inside the text spaces, '_', '-', '.'.
// Anything that would read as another type (true, null, 12, a date) is quoted.
func plainSafe(s string) bool {
	if s == "" || strings.HasSuffix(s, " ") {
		return false
	}
	for i, r := range s {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
		case i > 0 && (r == ' ' || r == '_' || r == '-' || r == '.'):
		default:
			return false
		}
	}
	switch strings.ToLower(s) {
	case "y", "n", "yes", "no", "on", "off", "true", "false", "null", "nan", "inf", "infinity":
		return false
	}
	var v any
	if err := yaml.Unmarshal([]byte(s), &v); err != nil {
		return false
	}
	got, ok := v.(string)
	return ok && got == s
}

func quoteDouble(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func quoteSingle(s string) string {
	return `'` + strings.ReplaceAll(s, `'`, `''`) + `'`
}

// format writes s as a YAML scalar in the style the old value had (quoted styles are
// kept; a plain value stays plain when that is safe). alwaysQuote forces double quotes
// for a value that was plain or absent.
func format(s string, old yaml.Style, alwaysQuote bool) string {
	switch {
	case old&yaml.DoubleQuotedStyle != 0:
		return quoteDouble(s)
	case old&yaml.SingleQuotedStyle != 0:
		return quoteSingle(s)
	case !alwaysQuote && plainSafe(s):
		return s
	}
	return quoteDouble(s)
}
