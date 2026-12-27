package clicmd

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

type ExitError struct {
	Code int
	Err  error
}

func (e ExitError) Error() string {
	if e.Err == nil {
		return "exit"
	}
	return e.Err.Error()
}

func (e ExitError) Unwrap() error { return e.Err }

var ErrReported = errors.New("error already reported")

var BeforeExit func(code int)

func ExitCode(code int) {
	if BeforeExit != nil {
		BeforeExit(code)
	}
	os.Exit(code)
}

func Exit(err error) {
	if err == nil {
		return
	}
	code := 1
	var exitErr ExitError
	if errors.As(err, &exitErr) && exitErr.Code != 0 {
		code = exitErr.Code
	}
	if !errors.Is(err, ErrReported) {
		fmt.Fprintf(os.Stderr, "%v\n", err)
	}
	ExitCode(code)
}

func Plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func Usage(msg string) error {
	return ExitError{Code: 1, Err: errors.New(msg)}
}

func RequireFlagValue(args []string, i int, flag string) (string, error) {
	if i+1 >= len(args) {
		return "", ExitError{Code: 1, Err: fmt.Errorf("%s requires a value", flag)}
	}
	return args[i+1], nil
}

// flag.Parse stops parsing at the first non-flag argument, so
// `hunkyard <file> --no-open` silently treats "--no-open" as a second file
// argument instead of a flag.
//
// boolFlags must name every flag (without leading dashes) that takes no
// value, so the argument that follows it isn't mistaken for its value.
func ReorderFlagsFirst(args []string, boolFlags map[string]bool) []string {
	flags := make([]string, 0, len(args))
	positional := make([]string, 0, len(args))
	sawTerminator := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			sawTerminator = true
			positional = append(positional, args[i+1:]...)
			break
		}
		if a == "-" || len(a) == 0 || a[0] != '-' {
			positional = append(positional, a)
			continue
		}
		flags = append(flags, a)
		if strings.Contains(a, "=") {
			continue
		}
		name := strings.TrimLeft(a, "-")
		if name == "h" || name == "help" || boolFlags[name] {
			continue
		}
		if i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	if sawTerminator {
		return append(append(flags, "--"), positional...)
	}
	return append(flags, positional...)
}
