package annotate

import (
	"fmt"
	"io"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type Finding struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	EndLine int    `json:"end_line"`
	Message string `json:"message"`
	Rule    string `json:"rule,omitempty"`
	Level   string `json:"level,omitempty"`
}

type Mark struct {
	Start int    `json:"start"`
	End   int    `json:"end"`
	Kind  string `json:"kind"`
}

type Annotations struct {
	Tool         string            `json:"tool"`
	Findings     []Finding         `json:"findings"`
	Marks        map[string][]Mark `json:"marks"`
	IgnoredFiles int               `json:"ignored_files"`
}

type Options struct {
	ModulePath string
	Root       string
}

var Formats = []string{"coverprofile", "lcov", "sarif", "go-test-json"}

const markUncovered = "uncovered"

func Parse(format string, r io.Reader, tool string, opts Options) (Annotations, error) {
	var (
		out Annotations
		err error
	)
	switch format {
	case "coverprofile":
		out, err = parseCoverprofile(r, opts)
	case "lcov":
		out, err = parseLcov(r, opts)
	case "sarif":
		out, err = parseSarif(r, opts)
	case "go-test-json":
		out, err = parseGoTest(r, opts)
	default:
		return Annotations{}, fmt.Errorf("unknown format %q (want one of %s)", format, strings.Join(Formats, ", "))
	}
	if err != nil {
		return Annotations{}, err
	}
	if tool != "" {
		out.Tool = tool
	}
	if out.Findings == nil {
		out.Findings = []Finding{}
	}
	if out.Marks == nil {
		out.Marks = map[string][]Mark{}
	}
	for p, marks := range out.Marks {
		out.Marks[p] = mergeMarks(marks)
	}
	return out, nil
}

func relativePath(p string, opts Options) string {
	p = strings.TrimPrefix(p, "file://")
	p = filepath.ToSlash(p)
	if opts.Root != "" {
		root := strings.TrimSuffix(filepath.ToSlash(opts.Root), "/") + "/"
		p = strings.TrimPrefix(p, root)
	}
	return strings.TrimPrefix(path.Clean(p), "./")
}

func mergeMarks(marks []Mark) []Mark {
	sort.Slice(marks, func(i, j int) bool { return marks[i].Start < marks[j].Start })
	merged := []Mark{}
	for _, m := range marks {
		if n := len(merged); n > 0 && merged[n-1].Kind == m.Kind && m.Start <= merged[n-1].End+1 {
			if m.End > merged[n-1].End {
				merged[n-1].End = m.End
			}
			continue
		}
		merged = append(merged, m)
	}
	return merged
}
