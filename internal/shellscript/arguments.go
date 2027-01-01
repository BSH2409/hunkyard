package shellscript

import (
	"slices"
	"strings"
)

// Arguments are the words after a program or a Git subcommand.
type Arguments struct {
	Flags, Operands []string
	Paths           []string // after --
	HasSeparator    bool
}

// ReadArguments takes the options whose value is the next word.
func ReadArguments(words []string, valued ...string) (read Arguments) {
	for i := 0; i < len(words); i++ {
		switch word := words[i]; {
		case word == "--":
			read.HasSeparator, read.Paths = true, slices.Clone(words[i+1:])
			return read
		case strings.HasPrefix(word, "-") && word != "-":
			flag, takesNext := cutValue(word, valued)
			read.Flags = append(read.Flags, flag)
			if takesNext {
				i++
			}
		default:
			read.Operands = append(read.Operands, word)
		}
	}
	return read
}

// cutValue leaves out a value in the same word: -bfix is -b with fix, not -f.
func cutValue(word string, valued []string) (flag string, takesNext bool) {
	if strings.HasPrefix(word, "--") {
		return word, slices.Contains(valued, word)
	}
	for at := 1; at < len(word); at++ {
		if slices.Contains(valued, "-"+word[at:at+1]) {
			return word[:at+1], at+1 == len(word)
		}
	}
	return word, false
}

// Has takes short options as letters, which may stand together in one word.
func (a Arguments) Has(short string, long ...string) bool {
	return slices.ContainsFunc(a.Flags, func(flag string) bool {
		if strings.HasPrefix(flag, "--") {
			return slices.Contains(long, flag)
		}
		return strings.ContainsAny(flag, short)
	})
}
