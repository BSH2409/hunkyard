package shellscript

import (
	"slices"
	"testing"
)

func TestReadNamesTheFileOnStandardInput(t *testing.T) {
	for command, want := range map[string][]string{
		"wc -l < notes.md":                       {"wc"},
		"echo $(< notes.md)":                     {"cat", "echo"},
		"while read -r l; do :; done < notes.md": {"read", ":", "cat"},
	} {
		var programs []string
		file := ""
		for _, run := range Read(command) {
			programs = append(programs, run.Words[0])
			if run.InputFile != "" {
				file = run.InputFile
			}
		}
		if !slices.Equal(programs, want) || file != "notes.md" {
			t.Errorf("%q ran %q with %q", command, programs, file)
		}
	}
}

func TestReadArguments(t *testing.T) {
	read := ReadArguments([]string{"-qbfix", "-m", "-f", "--source=main", "a", "-", "--", "-x"}, "-b", "-m")
	if !read.Has("q") || !read.Has("b") || !read.Has("m") || read.Has("fix") {
		t.Errorf("flags = %q", read.Flags)
	}
	if !slices.Equal(read.Operands, []string{"a", "-"}) || !read.HasSeparator || !slices.Equal(read.Paths, []string{"-x"}) {
		t.Errorf("operands = %q, paths = %q", read.Operands, read.Paths)
	}
}

func TestPathsOfGitBashOnWindows(t *testing.T) {
	for name, want := range map[string]string{
		"/":         "C:/",
		"/build":    "C:/build",
		`\build`:    `C:\build`,
		"/d":        "D:/",
		"/d/shop":   "D:/shop",
		"/data":     "C:/data",
		"build":     "build",
		"../build":  "../build",
		"D:/shop":   "D:/shop",
		"//host/it": "//host/it",
		"":          "",
	} {
		if got := windowsPath("C:", name); got != want {
			t.Errorf("%q\ngot  %q\nwant %q", name, got, want)
		}
	}
}
