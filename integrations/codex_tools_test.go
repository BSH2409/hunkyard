package integrationassets

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strings"
	"testing"
)

// A failure here means that every user has to trust the plugin's hooks again.
// Update the hash only for a change that is worth that, and say so in CHANGELOG.md.
func TestTheCodexPluginStaysAsItsUsersTrustedIt(t *testing.T) {
	files, err := CodexTools()
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if strings.HasPrefix(name, "hunkyard-tools/") {
			hash.Write([]byte(name + "\x00" + string(files[name]) + "\x00"))
		}
	}
	const trusted = "4330507a3f3df5f25571c6924281918c9bbeac4c319637bfb415e4054a58c0bb"
	if got := hex.EncodeToString(hash.Sum(nil)); got != trusted {
		t.Errorf("the plugin's files changed: %s", got)
	}
	if len(files[".agents/plugins/marketplace.json"]) == 0 {
		t.Error("the marketplace file is missing")
	}
}
