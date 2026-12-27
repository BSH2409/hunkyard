package prompt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
)

const (
	TrustUntilChange = "until_change"
	TrustAlways      = "always"
	TrustDefaults    = "defaults"
)

type TrustEntry struct {
	Mode        string `json:"mode"`
	ContentHash string `json:"content_hash,omitempty"`
}

func RepoRootHash(projectDir string) string {
	abs, err := filepath.Abs(projectDir)
	if err != nil {
		abs = projectDir
	}
	sum := sha256.Sum256([]byte(abs))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Hooks are included because project hooks run arbitrary code and must be gated
// by the same trust flow as project prompts.
func ContentHash(projectPrompts, projectHooks map[string]string, projectDir string) string {
	h := sha256.New()
	hashConfigMap(h, "prompt:", projectPrompts, projectDir)
	for _, path := range ListDiscoveredProjectPromptFiles(projectDir) {
		h.Write([]byte("discovered-prompt:"))
		h.Write([]byte(filepath.Base(path)))
		h.Write([]byte{0})
		if data, err := os.ReadFile(path); err == nil {
			h.Write(data)
		}
	}
	hashConfigMap(h, "hook:", projectHooks, projectDir)
	for _, path := range listDiscoveredProjectHookFiles(projectDir) {
		h.Write([]byte("discovered-hook:"))
		h.Write([]byte(filepath.Base(path)))
		h.Write([]byte{0})
		if data, err := os.ReadFile(path); err == nil {
			h.Write(data)
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func hashConfigMap(h hash.Hash, section string, m map[string]string, projectDir string) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := m[k]
		h.Write([]byte(section))
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(v))
		h.Write([]byte{0})
		if strings.HasPrefix(v, prefixFile) {
			if path, err := projectFilePath(strings.TrimPrefix(v, prefixFile), projectDir); err == nil {
				if data, err := os.ReadFile(path); err == nil {
					h.Write(data)
				}
			}
		}
	}
}

func LoadTrustedProjectPrompts() (map[string]TrustEntry, error) {
	path := config.GlobalConfigPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]TrustEntry{}, nil
		}
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	entry, ok := raw["trusted_project_prompts"]
	if !ok {
		return map[string]TrustEntry{}, nil
	}
	var out map[string]TrustEntry
	if err := json.Unmarshal(entry, &out); err != nil {
		return nil, err
	}
	if out == nil {
		return map[string]TrustEntry{}, nil
	}
	return out, nil
}

func SaveTrustChoice(projectDir string, mode string, contentHash string) error {
	key := RepoRootHash(projectDir)
	return config.SaveGlobalConfig(func(m map[string]json.RawMessage) error {
		trusted := map[string]TrustEntry{}
		if raw, ok := m["trusted_project_prompts"]; ok {
			_ = json.Unmarshal(raw, &trusted)
		}
		if trusted == nil {
			trusted = map[string]TrustEntry{}
		}
		entry := TrustEntry{Mode: mode}
		if mode == TrustUntilChange {
			entry.ContentHash = contentHash
		}
		trusted[key] = entry
		b, err := json.Marshal(trusted)
		if err != nil {
			return err
		}
		m["trusted_project_prompts"] = b
		return nil
	})
}

type TrustState struct {
	HasProjectPrompts bool
	Untrusted         bool
	UseProject        bool
	ContentHash       string
	Sources           []string
}

func EvaluateTrust(projectDir string, projectPrompts, projectHooks map[string]string) (TrustState, error) {
	st := TrustState{
		ContentHash: ContentHash(projectPrompts, projectHooks, projectDir),
		Sources:     ListProjectPromptSources(projectPrompts, projectDir),
	}
	st.Sources = append(st.Sources, listProjectHookSources(projectHooks, projectDir)...)

	discoveredPrompts := ListDiscoveredProjectPromptFiles(projectDir)
	for _, path := range discoveredPrompts {
		label := "project:" + filepath.ToSlash(filepath.Join(promptsSubdir, filepath.Base(path)))
		st.Sources = append(st.Sources, label)
	}
	discoveredHooks := listDiscoveredProjectHookFiles(projectDir)
	for _, path := range discoveredHooks {
		label := "project:" + filepath.ToSlash(filepath.Join(hooksSubdir, filepath.Base(path)))
		st.Sources = append(st.Sources, label)
	}

	if len(projectPrompts) == 0 && len(projectHooks) == 0 && len(discoveredPrompts) == 0 && len(discoveredHooks) == 0 {
		st.UseProject = false
		return st, nil
	}
	st.HasProjectPrompts = true

	trusted, err := LoadTrustedProjectPrompts()
	if err != nil {
		return st, fmt.Errorf("loading trust config: %w", err)
	}
	entry, ok := trusted[RepoRootHash(projectDir)]
	if !ok {
		st.Untrusted = true
		return st, nil
	}
	switch entry.Mode {
	case TrustDefaults:
		st.UseProject = false
		return st, nil
	case TrustAlways:
		st.UseProject = true
		return st, nil
	case TrustUntilChange:
		if entry.ContentHash != st.ContentHash {
			st.Untrusted = true
			return st, nil
		}
		st.UseProject = true
		return st, nil
	default:
		st.Untrusted = true
		return st, nil
	}
}

// Defined here (not in internal/hooks) to avoid an import cycle: internal/hooks
// already imports internal/prompt for resolution.
func listDiscoveredProjectHookFiles(projectDir string) []string {
	dir := filepath.Join(projectDir, hooksSubdir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sh") {
			continue
		}
		if !strings.HasPrefix(e.Name(), "on_finish_") {
			continue
		}
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out
}

func listProjectHookSources(projectHooks map[string]string, projectDir string) []string {
	if len(projectHooks) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	configPath := filepath.Join(projectDir, ".hunkyard.config.json")
	if _, err := os.Stat(configPath); err == nil {
		out = append(out, "project:.hunkyard.config.json")
		seen["project:.hunkyard.config.json"] = struct{}{}
	}
	for _, v := range projectHooks {
		if !strings.HasPrefix(v, prefixFile) {
			continue
		}
		rel := strings.TrimPrefix(v, prefixFile)
		label := "project:" + filepath.ToSlash(rel)
		if _, ok := seen[label]; ok {
			continue
		}
		seen[label] = struct{}{}
		out = append(out, label)
	}
	return out
}
