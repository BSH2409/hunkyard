package shellscript

import (
	"path/filepath"
	"strings"
)

// CommandText takes the command of a tool call: Codex also sends a list of words.
func CommandText(value any) string {
	switch command := value.(type) {
	case string:
		return command
	case []any:
		parts := make([]string, 0, len(command))
		for _, part := range command {
			if text, isText := part.(string); isText {
				parts = append(parts, text)
			}
		}
		if len(parts) > 0 && interpreters[filepath.Base(parts[0])] {
			for i := 1; i+1 < len(parts); i++ {
				if strings.HasPrefix(parts[i], "-") && strings.HasSuffix(parts[i], "c") {
					return parts[i+1]
				}
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}
