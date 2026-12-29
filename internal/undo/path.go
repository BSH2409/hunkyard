package undo

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Path is relative to the repository root and uses slashes. Git allows any bytes in a
// name, which JSON and a terminal do not, so both get such a name quoted.
type Path string

func (p Path) String() string {
	isPlain := utf8.ValidString(string(p)) && !strings.HasPrefix(string(p), `"`) &&
		!strings.ContainsFunc(string(p), func(r rune) bool { return !unicode.IsPrint(r) })
	if isPlain {
		return string(p)
	}
	return strconv.Quote(string(p))
}

func (p Path) MarshalText() ([]byte, error) { return []byte(p.String()), nil }

func (p *Path) UnmarshalText(text []byte) error {
	if !strings.HasPrefix(string(text), `"`) {
		*p = Path(text)
		return nil
	}
	name, err := strconv.Unquote(string(text))
	*p = Path(name)
	return err
}
