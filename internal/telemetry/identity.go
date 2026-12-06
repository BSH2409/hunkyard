package telemetry

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

var repoHashPattern = regexp.MustCompile(`^[0-9a-f]{12}$`)

const publicPackSource = "github.com/BSH2409/hunkyard-packs"

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

// HashSession hides a host session ID while keeping one session's events together.
func HashSession(id string) string {
	return shortHash(id)
}

// RepoHash keeps only the hash suffix of a repo key, since its label names the
// project; anything that does not end in 12 hex digits yields "".
func RepoHash(repoKey string) string {
	i := strings.LastIndex(repoKey, "-")
	if i < 0 || !repoHashPattern.MatchString(repoKey[i+1:]) {
		return ""
	}
	return repoKey[i+1:]
}

// PackLabel keeps the name of a pack from the public pack repository and
// hides every other name.
func PackLabel(name, source string) string {
	s := strings.TrimSuffix(strings.TrimSpace(source), ".git")
	s = strings.Replace(s, "git@github.com:", "github.com/", 1)
	for _, scheme := range []string{"https://", "http://", "ssh://git@"} {
		s = strings.TrimPrefix(s, scheme)
	}
	if strings.EqualFold(s, publicPackSource) {
		return name
	}
	return "private-" + shortHash(name)
}
