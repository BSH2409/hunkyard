package preferences

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Every hook call loads the current generation. Checking a generation in
// full (parsing its YAML, decoding it strictly, normalizing and validating
// every rule) takes tens of milliseconds once packs bring hundreds of rules,
// and a generation never changes after it is published. So the first full
// check leaves the checked generation in cache/<id>.json, tied to a
// fingerprint of the generation's files, and later loads read that instead.
// The files are hashed on every load, so a changed generation falls back to
// the full check.

const generationCacheVersion = 1

type generationCache struct {
	Version      int               `json:"version"`
	ID           string            `json:"id"`
	Fingerprint  string            `json:"fingerprint"`
	Rules        []rule            `json:"rules"`
	ProcessedIDs []string          `json:"processed_ids"`
	SourcePacks  map[string]any    `json:"source_packs"`
	PersonaFiles map[string]string `json:"persona_files"`
	Manifest     map[string]any    `json:"manifest"`
}

// generationFingerprint identifies a generation's exact files: its manifest
// and the digest of every other file.
func generationFingerprint(manifest []byte, digests map[string]string) string {
	names := make([]string, 0, len(digests))
	for name := range digests {
		names = append(names, name)
	}
	sort.Strings(names)
	material := []string{digest(string(manifest))}
	for _, name := range names {
		material = append(material, name+"\x00"+digests[name])
	}
	return digest(strings.Join(material, "\x00"))
}

func (s *Store) generationCachePath(id string) string {
	return s.dataPath("cache", id+".json")
}

// cachedGeneration is the generation id as its last full check left it,
// when the cache was left for exactly these files.
func (s *Store) cachedGeneration(id, fingerprint string) (*generation, bool) {
	data, err := regularFile(s.generationCachePath(id))
	if err != nil {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var cached generationCache
	if decoder.Decode(&cached) != nil || cached.Version != generationCacheVersion || cached.ID != id || cached.Fingerprint != fingerprint || cached.Rules == nil {
		return nil, false
	}
	return &generation{ID: id, Rules: validatedRuleSet{issuer: s, rules: cached.Rules}, ProcessedIDs: cached.ProcessedIDs, SourcePacks: cached.SourcePacks, PersonaFiles: cached.PersonaFiles, Manifest: cached.Manifest}, true
}

// cacheGeneration leaves a fully checked generation for later loads and
// removes the caches of other generations. A failure only costs speed.
func (s *Store) cacheGeneration(g *generation, fingerprint string) {
	data, err := json.Marshal(generationCache{Version: generationCacheVersion, ID: g.ID, Fingerprint: fingerprint, Rules: g.Rules.rules, ProcessedIDs: g.ProcessedIDs, SourcePacks: g.SourcePacks, PersonaFiles: g.PersonaFiles, Manifest: g.Manifest})
	if err != nil || ensureDirectory(s.dataPath("cache")) != nil {
		return
	}
	if atomicReplace(s.generationCachePath(g.ID), data) != nil {
		return
	}
	entries, _ := os.ReadDir(s.dataPath("cache"))
	for _, entry := range entries {
		if name := entry.Name(); strings.HasSuffix(name, ".json") && name != g.ID+".json" {
			_ = os.Remove(filepath.Join(s.dataPath("cache"), name))
		}
	}
}
