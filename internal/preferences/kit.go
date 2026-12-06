package preferences

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/BSH2409/hunkyard/internal/strictjson"
)

// A kit names the packs that make up one kind of developer, so they
// install together. Each pack stays an ordinary pack afterwards.
type kitManifest struct {
	SchemaVersion int       `json:"schema_version"`
	Name          string    `json:"name"`
	Version       string    `json:"version"`
	Title         string    `json:"title,omitempty"`
	Description   string    `json:"description,omitempty"`
	Packs         []kitPack `json:"packs"`
}

type kitPack struct {
	Name string `json:"name"`
	// Source is a folder inside the kit's repository, or a pack source of
	// its own ("URL#ref//subdir").
	Source   string `json:"source"`
	Optional bool   `json:"optional,omitempty"`
}

// kitEntry is one installed kit in the pack registry.
type kitEntry struct {
	Version string     `json:"version"`
	Title   string     `json:"title,omitempty"`
	Source  packSource `json:"source"`
	File    string     `json:"file"`
	Packs   []string   `json:"packs"`
}

func readKit(path string) (kitManifest, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return kitManifest{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > packFileLimit {
		return kitManifest{}, fmt.Errorf("a kit file is a regular file of at most 1 MiB")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return kitManifest{}, err
	}
	var kit kitManifest
	if err := strictjson.Decode(data, &kit); err != nil || kit.SchemaVersion != 1 {
		return kitManifest{}, fmt.Errorf("invalid kit file")
	}
	if !packNamePattern.MatchString("shared-"+kit.Name) || strings.TrimSpace(kit.Version) == "" || len(kit.Packs) == 0 || len(kit.Packs) > packFilesLimit {
		return kitManifest{}, fmt.Errorf("a kit needs a lowercase name, a version and packs")
	}
	for _, pack := range kit.Packs {
		if !packNamePattern.MatchString("shared-"+pack.Name) || pack.Source == "" {
			return kitManifest{}, fmt.Errorf("kit pack %q needs a lowercase name and a source", pack.Name)
		}
	}
	return kit, nil
}

// installKit installs the packs a kit file lists. source is the kit's
// repository (a folder or git source) and file the kit file inside it.
// Optional packs install when named in with, or all of them with "*".
func (s *Store) installKit(source packSource, file string, with []string, reach []packReach, apply bool) (map[string]any, error) {
	work, err := os.MkdirTemp("", "hunkyard-kit-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	source.Subdir = ""
	root, _, commit, err := source.fetch(filepath.Join(work, "source"))
	if err != nil {
		return nil, err
	}
	source.Commit = commit
	file = filepath.ToSlash(filepath.Clean("/" + file))[1:]
	kit, err := readKit(filepath.Join(root, filepath.FromSlash(file)))
	if err != nil {
		return nil, err
	}
	results := []map[string]any{}
	installed := []string{}
	skipped := []string{}
	for _, pack := range kit.Packs {
		if pack.Optional && !slices.Contains(with, pack.Name) && !slices.Contains(with, "*") {
			skipped = append(skipped, pack.Name)
			continue
		}
		result, err := s.installKitPack(pack, source, root, reach, apply)
		if err != nil {
			return nil, fmt.Errorf("pack %s: %w", pack.Name, err)
		}
		if result["pack"] != "shared-"+pack.Name {
			return nil, fmt.Errorf("kit lists pack %s but its source holds %v", pack.Name, result["pack"])
		}
		delete(result, "rules")
		results = append(results, result)
		installed = append(installed, "shared-"+pack.Name)
	}
	status := "preview"
	if apply {
		status = "installed"
		err = s.withGenerationLock(func() error {
			registry := s.loadPackRegistry()
			if registry.Kits == nil {
				registry.Kits = map[string]kitEntry{}
			}
			registry.Kits[kit.Name] = kitEntry{Version: kit.Version, Title: kit.Title, Source: source, File: file, Packs: installed}
			return s.savePackRegistry(registry)
		})
		if err == nil {
			rules := 0
			for _, result := range results {
				added, _ := result["added"].(int)
				changed, _ := result["changed"].(int)
				rules += added + changed
			}
			s.recordPack("kit_install", kit.Name, source.Git, rules)
		}
	}
	return map[string]any{"status": status, "kit": kit.Name, "version": kit.Version, "title": kit.Title, "packs": results, "optional_not_installed": skipped}, err
}

// installKitPack installs one pack of a kit: from the kit's own repository
// at root, or from the pack's own source.
func (s *Store) installKitPack(pack kitPack, source packSource, root string, reach []packReach, apply bool) (map[string]any, error) {
	if strings.Contains(pack.Source, "://") || strings.HasPrefix(pack.Source, "git@") {
		own, err := parsePackSource(pack.Source)
		if err != nil {
			return nil, err
		}
		return s.installPack(own, reach, apply)
	}
	inside := source
	inside.Subdir = filepath.ToSlash(filepath.Clean("/" + pack.Source))[1:]
	folder := filepath.Join(root, filepath.FromSlash(inside.Subdir))
	if source.Git == "" {
		inside = packSource{Path: folder}
	}
	return s.installPackFolder(folder, inside, reach, apply)
}

// removeKit forgets a kit and removes the packs no other kit lists.
func (s *Store) removeKit(name string) (map[string]any, error) {
	registry := s.loadPackRegistry()
	kit, known := registry.Kits[name]
	if !known {
		return nil, fmt.Errorf("no kit named %s", name)
	}
	needed := map[string]bool{}
	for other, entry := range registry.Kits {
		if other != name {
			for _, pack := range entry.Packs {
				needed[pack] = true
			}
		}
	}
	removed := []string{}
	for _, pack := range kit.Packs {
		if _, installed := registry.Packs[pack]; !installed || needed[pack] {
			continue
		}
		if _, err := s.removePack(pack); err != nil {
			return nil, err
		}
		removed = append(removed, pack)
	}
	err := s.withGenerationLock(func() error {
		registry := s.loadPackRegistry()
		delete(registry.Kits, name)
		return s.savePackRegistry(registry)
	})
	return map[string]any{"status": "removed", "kit": name, "packs_removed": removed}, err
}

func (s *Store) listKits() []map[string]any {
	registry := s.loadPackRegistry()
	names := make([]string, 0, len(registry.Kits))
	for name := range registry.Kits {
		names = append(names, name)
	}
	sort.Strings(names)
	kits := []map[string]any{}
	for _, name := range names {
		entry := registry.Kits[name]
		data, _ := json.Marshal(entry)
		listed := map[string]any{}
		_ = json.Unmarshal(data, &listed)
		listed["name"] = name
		kits = append(kits, listed)
	}
	return kits
}
