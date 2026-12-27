package diff

import (
	"fmt"
	"strings"
)

type DiffEntry struct {
	Type    string `json:"type"`
	OldLine int    `json:"old_line,omitempty"`
	NewLine int    `json:"new_line,omitempty"`
	Text    string `json:"text"`
}

type DiffHunk struct {
	OldStart int
	OldCount int
	NewStart int
	NewCount int
	Header   string
	Lines    []DiffLine
}

type DiffLine struct {
	Type           string
	Content        string
	OldNum         int
	NewNum         int
	NoFinalNewline bool `json:",omitempty"`
}

// Lines the two versions share at the start and end are emitted as unchanged
// without entering the O(n·m) search, so a small edit to a long plan costs
// about the size of the edit.
func ComputeLineDiff(oldContent, newContent string) []DiffEntry {
	oldLines := SplitLines(oldContent)
	newLines := SplitLines(newContent)
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}
	entries := make([]DiffEntry, 0, len(oldLines)+len(newLines)-prefix-suffix)
	for i := 0; i < prefix; i++ {
		entries = append(entries, DiffEntry{Type: "unchanged", OldLine: i + 1, NewLine: i + 1, Text: oldLines[i]})
	}
	entries = append(entries, hirschbergDiff(oldLines[prefix:len(oldLines)-suffix], newLines[prefix:len(newLines)-suffix], prefix, prefix)...)
	for i := suffix; i > 0; i-- {
		oldIdx, newIdx := len(oldLines)-i, len(newLines)-i
		entries = append(entries, DiffEntry{Type: "unchanged", OldLine: oldIdx + 1, NewLine: newIdx + 1, Text: oldLines[oldIdx]})
	}
	return entries
}

func hirschbergDiff(old, new []string, oldOff, newOff int) []DiffEntry {
	m, n := len(old), len(new)

	if m == 0 {
		return allAdded(new, newOff)
	}
	if n == 0 {
		return allRemoved(old, oldOff)
	}
	if m == 1 {
		return diffSingleOld(old[0], new, oldOff, newOff)
	}

	mid := m / 2

	topRow := lcsForwardRow(old[:mid], new)
	botRow := lcsBackwardRow(old[mid:], new)

	bestK := 0
	bestScore := topRow[0] + botRow[n]
	for k := 1; k <= n; k++ {
		score := topRow[k] + botRow[n-k]
		if score > bestScore {
			bestScore = score
			bestK = k
		}
	}

	left := hirschbergDiff(old[:mid], new[:bestK], oldOff, newOff)
	right := hirschbergDiff(old[mid:], new[bestK:], oldOff+mid, newOff+bestK)
	return append(left, right...)
}

func diffSingleOld(oldLine string, new []string, oldOff, newOff int) []DiffEntry {
	matchIdx := -1
	for i, line := range new {
		if line == oldLine {
			matchIdx = i
			break
		}
	}

	if matchIdx < 0 {
		entries := make([]DiffEntry, 0, 1+len(new))
		entries = append(entries, DiffEntry{Type: "removed", OldLine: oldOff + 1, Text: oldLine})
		for i, line := range new {
			entries = append(entries, DiffEntry{Type: "added", NewLine: newOff + i + 1, Text: line})
		}
		return entries
	}

	entries := make([]DiffEntry, 0, len(new))
	for i := 0; i < matchIdx; i++ {
		entries = append(entries, DiffEntry{Type: "added", NewLine: newOff + i + 1, Text: new[i]})
	}
	entries = append(entries, DiffEntry{
		Type: "unchanged", OldLine: oldOff + 1, NewLine: newOff + matchIdx + 1, Text: oldLine,
	})
	for i := matchIdx + 1; i < len(new); i++ {
		entries = append(entries, DiffEntry{Type: "added", NewLine: newOff + i + 1, Text: new[i]})
	}
	return entries
}

func allAdded(lines []string, offset int) []DiffEntry {
	entries := make([]DiffEntry, len(lines))
	for i, line := range lines {
		entries[i] = DiffEntry{Type: "added", NewLine: offset + i + 1, Text: line}
	}
	return entries
}

func allRemoved(lines []string, offset int) []DiffEntry {
	entries := make([]DiffEntry, len(lines))
	for i, line := range lines {
		entries[i] = DiffEntry{Type: "removed", OldLine: offset + i + 1, Text: line}
	}
	return entries
}

func lcsForwardRow(old, new []string) []int {
	n := len(new)
	prev := make([]int, n+1)
	curr := make([]int, n+1)
	for _, oldLine := range old {
		for j := 1; j <= n; j++ {
			switch {
			case oldLine == new[j-1]:
				curr[j] = prev[j-1] + 1
			case prev[j] >= curr[j-1]:
				curr[j] = prev[j]
			default:
				curr[j] = curr[j-1]
			}
		}
		prev, curr = curr, prev
		for j := range curr {
			curr[j] = 0
		}
	}
	return prev
}

func lcsBackwardRow(old, new []string) []int {
	n := len(new)
	prev := make([]int, n+1)
	curr := make([]int, n+1)
	for i := len(old) - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			switch {
			case old[i] == new[j]:
				curr[n-j] = prev[n-j-1] + 1
			case prev[n-j] >= curr[n-j-1]:
				curr[n-j] = prev[n-j]
			default:
				curr[n-j] = curr[n-j-1]
			}
		}
		prev, curr = curr, prev
		for j := range curr {
			curr[j] = 0
		}
	}
	return prev
}

func MapOldLineToNew(entries []DiffEntry) map[int]int {
	m := make(map[int]int)
	for _, e := range entries {
		if e.Type == "unchanged" {
			m[e.OldLine] = e.NewLine
		}
	}
	nextNewLine := 0
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.NewLine > 0 {
			nextNewLine = e.NewLine
		}
		if e.Type == "removed" {
			if _, ok := m[e.OldLine]; !ok {
				m[e.OldLine] = nextNewLine
			}
		}
	}
	if nextNewLine == 0 {
		lastNewLine := 0
		for _, e := range entries {
			if e.NewLine > 0 {
				lastNewLine = e.NewLine
			}
		}
		if lastNewLine > 0 {
			for _, e := range entries {
				if e.Type == "removed" && m[e.OldLine] == 0 {
					m[e.OldLine] = lastNewLine
				}
			}
		}
	}
	return m
}

func groupChangedIndices(changedIndices []int, contextLines int) [][2]int {
	var groups [][2]int
	groupStart := changedIndices[0]
	groupEnd := changedIndices[0]
	for _, ci := range changedIndices[1:] {
		if ci-groupEnd > 2*contextLines {
			groups = append(groups, [2]int{groupStart, groupEnd})
			groupStart = ci
		}
		groupEnd = ci
	}
	groups = append(groups, [2]int{groupStart, groupEnd})
	return groups
}

func entryToDiffLine(e DiffEntry) (DiffLine, int, int) {
	switch e.Type {
	case "unchanged":
		return DiffLine{Type: "context", Content: e.Text, OldNum: e.OldLine, NewNum: e.NewLine}, 1, 1
	case "removed":
		return DiffLine{Type: "del", Content: e.Text, OldNum: e.OldLine}, 1, 0
	case "added":
		return DiffLine{Type: "add", Content: e.Text, NewNum: e.NewLine}, 0, 1
	default:
		return DiffLine{}, 0, 0
	}
}

func buildHunkFromGroup(entries []DiffEntry, gStart, gEnd, contextLines int) DiffHunk {
	start := gStart - contextLines
	if start < 0 {
		start = 0
	}
	end := gEnd + contextLines
	if end >= len(entries) {
		end = len(entries) - 1
	}

	var lines []DiffLine
	var oldStart, newStart, oldCount, newCount int
	for i := start; i <= end; i++ {
		dl, oldInc, newInc := entryToDiffLine(entries[i])
		oldCount += oldInc
		newCount += newInc
		if oldStart == 0 && dl.OldNum > 0 {
			oldStart = dl.OldNum
		}
		if newStart == 0 && dl.NewNum > 0 {
			newStart = dl.NewNum
		}
		lines = append(lines, dl)
	}
	if oldStart == 0 {
		oldStart = 1
	}
	if newStart == 0 {
		newStart = 1
	}

	return DiffHunk{
		OldStart: oldStart, OldCount: oldCount,
		NewStart: newStart, NewCount: newCount,
		Header: fmt.Sprintf("@@ -%d,%d +%d,%d @@", oldStart, oldCount, newStart, newCount),
		Lines:  lines,
	}
}

// Same format as git diff, so the frontend can use one unified renderer.
func DiffEntriesToHunks(entries []DiffEntry) []DiffHunk {
	if len(entries) == 0 {
		return nil
	}

	const contextLines = 3

	var changedIndices []int
	for i, e := range entries {
		if e.Type != "unchanged" {
			changedIndices = append(changedIndices, i)
		}
	}
	if len(changedIndices) == 0 {
		return nil
	}

	groups := groupChangedIndices(changedIndices, contextLines)

	hunks := make([]DiffHunk, 0, len(groups))
	for _, g := range groups {
		hunks = append(hunks, buildHunkFromGroup(entries, g[0], g[1], contextLines))
	}
	return hunks
}

func SplitLines(content string) []string {
	if content == "" {
		return []string{}
	}
	return strings.Split(content, "\n")
}
