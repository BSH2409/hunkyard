package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/localonly"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/BSH2409/hunkyard/internal/prompt"
)

func runInstall(args []string) {
	target, force, global := parseInstallArgs(args)
	if global {
		home, err := os.UserHomeDir()
		if err == nil {
			err = os.Chdir(home)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			clicmd.ExitCode(1)
		}
	}
	if target == "" {
		printInstallUsage()
		clicmd.ExitCode(1)
	}
	if err := runInstallTarget(target, force); err != nil {
		fmt.Fprintln(os.Stderr, "Error: "+err.Error())
		clicmd.ExitCode(1)
	}
}

func parseInstallArgs(args []string) (target string, force, global bool) {
	for _, a := range args {
		switch {
		case a == "--global" || a == "-g":
			global = true
		case a == "--force" || a == "-f":
			force = true
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(os.Stderr, "Unknown flag: %s\n", a)
			clicmd.ExitCode(1)
		default:
			if target != "" {
				fmt.Fprintf(os.Stderr, "Error: only one target allowed (got %q and %q)\n", target, a)
				clicmd.ExitCode(1)
			}
			target = a
		}
	}
	return target, force, global
}

func printInstallUsage() {
	fmt.Fprintln(os.Stderr, "Usage: hunkyard install [--global|-g] [--force|-f] <agent|all|prompts>")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Options:")
	fmt.Fprintln(os.Stderr, "  -g, --global Install for the user, independent of the current repository")
	fmt.Fprintln(os.Stderr, "  -f, --force  Overwrite existing integration files")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Available agents:")
	for _, a := range availableIntegrations() {
		fmt.Fprintf(os.Stderr, "  %s\n", a)
	}
	fmt.Fprintln(os.Stderr, "  all")
	fmt.Fprintln(os.Stderr, "  prompts")
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Animate Hunkyard's status line in Claude Code (adds a mod to the profile in use):")
	fmt.Fprintln(os.Stderr, "  hunkyard install "+claudeStatuslineTarget)
	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "Install stock finish templates:")
	fmt.Fprintln(os.Stderr, "  cd ~ && hunkyard install prompts     # ~/.hunkyard/prompts/")
	fmt.Fprintln(os.Stderr, "  hunkyard install prompts             # .hunkyard/prompts/ in cwd (from repo root)")
}

func runInstallTarget(target string, force bool) error {
	if target == "claude" {
		target = "claude-code"
	}
	if target == "prompts" {
		return installPrompts(force)
	}
	if target == claudeStatuslineTarget {
		return installClaudeStatusline("", os.Stdout)
	}
	if target == "all" {
		return installAllIntegrations(force)
	}
	return installIntegration(target, force)
}

func installAllIntegrations(force bool) error {
	var hadErr bool
	for _, name := range availableIntegrations() {
		if err := installIntegration(name, force); err != nil {
			fmt.Fprintf(os.Stderr, "  Failed: %s: %v\n", name, err)
			hadErr = true
			continue
		}
	}
	if hadErr {
		return errors.New("one or more integrations failed to install")
	}
	return nil
}

func installPrompts(force bool) error {
	cwd := mustGetwd()
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dest := filepath.Join(cwd, ".hunkyard", "prompts")
	if isGlobalInstall(cwd, home) {
		dest = filepath.Join(home, ".hunkyard", "prompts")
	}
	fmt.Printf("Installing stock finish prompts to %s\n", dest)
	return prompt.InstallPrompts(dest, force)
}

// globalDestKind selects how an integration's globalDest is interpreted.
type globalDestKind int

const (
	// globalDestNone means the integration has no separate global path —
	// use dest joined to home (the default for global installs).
	globalDestNone globalDestKind = iota
	// globalDestRelHome: globalDest is relative to $HOME.
	globalDestRelHome
)

type integration struct {
	source string // path inside integrations/ embed
	dest   string // destination relative to cwd
	hint   string // usage hint printed after install
	// globalDest, when set together with a non-zero globalDestKind, overrides
	// dest in global mode (cwd == $HOME). The kind determines how it's
	// resolved (see globalDestKind).
	globalDest     string
	globalDestKind globalDestKind
}

// skillReferences are the files beside SKILL.md, the same for every host.
var skillReferences = []string{"review-workflow.md", "rules.md", "rule-writing.md", "polish.md", "maintenance.md", "maintenance-proposal.json"}

var integrationMap = map[string][]integration{
	"claude-code": hunkyardSkill("integrations/claude-code/skills", ".claude/skills", "", "Run /hunkyard in Claude Code to start a review loop"),
	"codex":       hunkyardSkill("integrations/codex/skills", ".agents/skills", "", "Use $hunkyard in Codex to start a review loop"),
	"codex-plugin": append([]integration{
		{source: "integrations/codex/plugin/hunkyard/.codex-plugin/plugin.json", dest: "plugins/hunkyard/.codex-plugin/plugin.json", globalDest: ".codex/plugins/hunkyard/.codex-plugin/plugin.json", globalDestKind: globalDestRelHome, hint: "The Hunkyard plugin is registered in the local Codex plugin marketplace"},
		{source: "integrations/codex/plugin/hunkyard/hooks/hooks.json", dest: "plugins/hunkyard/hooks/hooks.json", globalDest: ".codex/plugins/hunkyard/hooks/hooks.json", globalDestKind: globalDestRelHome, hint: "The Hunkyard plugin uses explicit review commands; automatic plan hooks are disabled"},
	}, hunkyardSkill("integrations/codex/plugin/hunkyard/skills", "plugins/hunkyard/skills", ".codex/plugins/hunkyard/skills", "The plugin-packaged hunkyard skill is available to Codex as $hunkyard")...),
}

// hunkyardSkill lists the hunkyard skill's files, from one skills folder in
// the binary to one on disk.
func hunkyardSkill(source, dest, globalDest, hint string) []integration {
	names := []string{"SKILL.md"}
	for _, reference := range skillReferences {
		names = append(names, "references/"+reference)
	}
	files := make([]integration, 0, len(names))
	for _, name := range names {
		file := integration{source: source + "/hunkyard/" + name, dest: dest + "/hunkyard/" + name}
		if globalDest != "" {
			file.globalDest, file.globalDestKind = globalDest+"/hunkyard/"+name, globalDestRelHome
		}
		files = append(files, file)
	}
	files[0].hint = hint
	return files
}

// retiredSkillFolders lists, per integration, the "skills" folder in a project
// and in the home directory where an earlier version may have left skills.
var retiredSkillFolders = map[string]struct{ project, global string }{
	"claude-code":  {".claude/skills", ".claude/skills"},
	"codex":        {".agents/skills", ".agents/skills"},
	"codex-plugin": {"plugins/hunkyard/skills", ".codex/plugins/hunkyard/skills"},
}

// availableIntegrations returns the sorted list of integration names that
// `hunkyard install <name>` accepts, derived from integrationMap keys.
func availableIntegrations() []string {
	if localonly.Enabled() {
		return []string{"claude-code", "codex"}
	}
	names := make([]string, 0, len(integrationMap))
	for name := range integrationMap {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// isGlobalInstall reports whether the install should be treated as global
// (user-wide) rather than project-scoped. True when cwd == $HOME.
func isGlobalInstall(cwd, home string) bool {
	if cwd == "" || home == "" {
		return false
	}
	a, errA := filepath.Abs(cwd)
	b, errB := filepath.Abs(home)
	if errA != nil || errB != nil {
		return cwd == home
	}
	return a == b
}

// resolveGlobalDest expands an integration's globalDest into an absolute
// path according to its globalDestKind.
func resolveGlobalDest(kind globalDestKind, globalDest, home string) (string, error) {
	switch kind {
	case globalDestRelHome, globalDestNone:
		if filepath.IsAbs(globalDest) {
			return globalDest, nil
		}
		return filepath.Join(home, globalDest), nil
	default:
		return "", fmt.Errorf("unknown globalDestKind %d", kind)
	}
}

// installIntegration installs the named agent integration. It returns an
// error suitable for printing to stderr; callers decide whether to exit or
// continue (the `install all` loop continues past per-agent failures).
func installIntegration(name string, force bool) error {
	files, ok := integrationMap[name]
	if !ok {
		var b strings.Builder
		fmt.Fprintf(&b, "unknown agent: %s\n\nAvailable agents:\n", name)
		for _, a := range availableIntegrations() {
			fmt.Fprintf(&b, "  %s\n", a)
		}
		return errors.New(strings.TrimRight(b.String(), "\n"))
	}
	cwd := mustGetwd()
	home, _ := os.UserHomeDir()
	global := isGlobalInstall(cwd, home)

	var hints []string
	codexMarketplaceName := ""
	if name == "codex-plugin" {
		var err error
		codexMarketplaceName, err = installCodexPluginMarketplace(codexPluginMarketplacePath(global, home), codexPluginMarketplaceSourcePath(global), force)
		if err != nil {
			return err
		}
		for _, f := range integrationMap["codex"] {
			dest := destFor(f, global, home, "codex")
			if err := installOneFile(f, dest, force); err != nil {
				return err
			}
			if f.hint != "" {
				hints = append(hints, f.hint)
			}
		}
		removeRetiredSkills("codex", global, home)
	}
	for _, f := range files {
		dest := destFor(f, global, home, name)
		if err := installOneFile(f, dest, force || name == "codex-plugin"); err != nil {
			return err
		}
		if f.hint != "" {
			hints = append(hints, f.hint)
		}
	}
	removeRetiredSkills(name, global, home)
	if name == "codex-plugin" {
		if err := installCodexPluginActivation(home, codexMarketplaceName); err != nil {
			return err
		}
		hints = append(hints, "The Hunkyard Codex plugin is enabled as hunkyard@"+codexMarketplaceName)
	}
	printUniqueHints(hints)
	fmt.Println()
	return nil
}

// removeRetiredSkills deletes the skills an earlier version installed for the
// named integration. Only content Hunkyard shipped is deleted: an edited
// file is kept with a warning.
func removeRetiredSkills(name string, global bool, home string) {
	var touched []string
	for _, dest := range retiredSkillPaths(name, global, home) {
		if removeRetiredFile(dest.path, dest.hashes) {
			touched = append(touched, dest.path)
		}
	}
	for _, dest := range touched {
		pruneRetiredSkillDir(dest)
	}
}

type retiredPath struct {
	path   string
	hashes []string
}

func retiredSkillPaths(name string, global bool, home string) []retiredPath {
	folder := retiredSkillFolders[name]
	skills := folder.project
	if global {
		skills = filepath.Join(home, folder.global)
		if inProfile, ok := claudeConfigDirPath(folder.global); ok {
			skills = inProfile
		}
	}
	paths := make([]retiredPath, 0, len(retiredSkillFiles))
	for _, file := range retiredSkillFiles {
		paths = append(paths, retiredPath{filepath.Join(skills, filepath.FromSlash(file.name)), file.hashes})
	}
	return paths
}

// removeRetiredFile removes dest when it holds a version Hunkyard shipped and
// reports whether its skill folder may now need pruning. It never deletes
// through a symlinked skill folder: that copy belongs to its target.
func removeRetiredFile(dest string, hashes []string) bool {
	if symlinkedSkillDir(dest) != "" {
		return true
	}
	data, err := os.ReadFile(dest)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not inspect obsolete Hunkyard skill file %s: %v\n", dest, err)
		return false
	}
	if !slices.Contains(hashes, computeFileHash(data)) {
		fmt.Fprintf(os.Stderr, "Warning: kept %s because it was edited; Hunkyard does not use it, so remove it yourself\n", dest)
		return false
	}
	if err := os.Remove(dest); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not remove obsolete Hunkyard skill file %s: %v\n", dest, err)
		return false
	}
	fmt.Printf("  Removed:   %s\n", dest)
	return true
}

// pruneRetiredSkillDir removes the folders a removal emptied, up to the
// skill folder under "skills", and a skill symlink whose target is gone.
func pruneRetiredSkillDir(dest string) {
	if link := symlinkedSkillDir(dest); link != "" {
		if _, err := os.Stat(link); errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(link)
		}
		return
	}
	for dir := filepath.Dir(dest); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if filepath.Base(dir) == "skills" || os.Remove(dir) != nil { // Remove fails on a non-empty folder
			return
		}
		if filepath.Base(filepath.Dir(dir)) == "skills" {
			return
		}
	}
}

// destFor returns the destination path for an integration file, accounting
// for global vs project install mode.
func destFor(f integration, global bool, home, name string) string {
	if global && f.globalDest != "" {
		resolved, err := resolveGlobalDest(f.globalDestKind, f.globalDest, home)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error resolving global destination for %s: %v\n", name, err)
			clicmd.ExitCode(1)
		}
		return resolved
	}
	if global {
		if dest, ok := claudeConfigDirPath(f.dest); ok {
			return dest
		}
	}
	return f.dest
}

// claudeConfigDirPath maps a ".claude/" dest into $CLAUDE_CONFIG_DIR, which
// Claude Code reads user-level skills from instead of ~/.claude when set.
func claudeConfigDirPath(dest string) (string, bool) {
	rest, ok := strings.CutPrefix(filepath.ToSlash(dest), ".claude/")
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if !ok || dir == "" {
		return "", false
	}
	return filepath.Join(dir, filepath.FromSlash(rest)), true
}

// symlinkedSkillDir returns the skill folder containing dest (the folder
// directly under a "skills" directory) when that folder is a symlink, so an
// install never writes through it into another tool's copy of the skill.
func symlinkedSkillDir(dest string) string {
	parts := strings.Split(filepath.ToSlash(dest), "/")
	for i := len(parts) - 2; i > 0; i-- {
		if parts[i-1] != "skills" {
			continue
		}
		dir := filepath.FromSlash(strings.Join(parts[:i+1], "/"))
		if info, err := os.Lstat(dir); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return dir
		}
		return ""
	}
	return ""
}

// installOneFile copies a single embedded integration file to dest, skipping
// if it already exists (unless force is set).
func installOneFile(f integration, dest string, force bool) error {
	if link := symlinkedSkillDir(dest); link != "" {
		if !force {
			fmt.Printf("  Skipped:   %s (skill folder is a symlink, use --force to replace it with a copy)\n", dest)
			return nil
		}
		if err := os.Remove(link); err != nil {
			return fmt.Errorf("replacing symlinked skill folder %s: %w", link, err)
		}
		fmt.Printf("  Replaced:  %s (was a symlink; installing a copy)\n", link)
	}
	if !force {
		if _, err := os.Stat(dest); err == nil {
			fmt.Printf("  Skipped:   %s (already exists, use --force to overwrite)\n", dest)
			return nil
		}
	}
	data, err := integrationsFS.ReadFile(f.source)
	if err != nil {
		return fmt.Errorf("reading embedded file %s: %w", f.source, err)
	}
	if err := atomicWriteFile(dest, data, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", dest, err)
	}
	fmt.Printf("  Installed: %s\n", dest)
	return nil
}

func codexPluginMarketplacePath(global bool, home string) string {
	if global {
		return filepath.Join(home, ".agents", "plugins", "marketplace.json")
	}
	return filepath.Join(".agents", "plugins", "marketplace.json")
}

func codexPluginMarketplaceSourcePath(global bool) string {
	if global {
		return "./.codex/plugins/hunkyard"
	}
	return "./plugins/hunkyard"
}

type codexPluginMarketplace struct {
	Name      string
	Interface codexPluginMarketplaceInterface
	Plugins   []codexMarketplacePlugin
	Extra     map[string]json.RawMessage
}

func (m *codexPluginMarketplace) UnmarshalJSON(data []byte) error {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if v, ok := raw["name"]; ok {
		if err := json.Unmarshal(v, &m.Name); err != nil {
			return fmt.Errorf("name: %w", err)
		}
		delete(raw, "name")
	}
	if v, ok := raw["interface"]; ok {
		if err := json.Unmarshal(v, &m.Interface); err != nil {
			return fmt.Errorf("interface: %w", err)
		}
		delete(raw, "interface")
	}
	if v, ok := raw["plugins"]; ok {
		if err := json.Unmarshal(v, &m.Plugins); err != nil {
			return fmt.Errorf("plugins: %w", err)
		}
		delete(raw, "plugins")
	}
	m.Extra = raw
	return nil
}

func (m codexPluginMarketplace) MarshalJSON() ([]byte, error) {
	raw := cloneRawMessages(m.Extra)
	if m.Name != "" {
		data, err := json.Marshal(m.Name)
		if err != nil {
			return nil, err
		}
		raw["name"] = data
	}
	if !m.Interface.empty() {
		data, err := json.Marshal(m.Interface)
		if err != nil {
			return nil, err
		}
		raw["interface"] = data
	}
	if m.Plugins != nil {
		data, err := json.Marshal(m.Plugins)
		if err != nil {
			return nil, err
		}
		raw["plugins"] = data
	}
	return json.Marshal(raw)
}

type codexPluginMarketplaceInterface struct {
	DisplayName string
	Extra       map[string]json.RawMessage
}

func (i *codexPluginMarketplaceInterface) UnmarshalJSON(data []byte) error {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if v, ok := raw["displayName"]; ok {
		if err := json.Unmarshal(v, &i.DisplayName); err != nil {
			return fmt.Errorf("displayName: %w", err)
		}
		delete(raw, "displayName")
	}
	i.Extra = raw
	return nil
}

func (i codexPluginMarketplaceInterface) MarshalJSON() ([]byte, error) {
	raw := cloneRawMessages(i.Extra)
	if i.DisplayName != "" {
		data, err := json.Marshal(i.DisplayName)
		if err != nil {
			return nil, err
		}
		raw["displayName"] = data
	}
	return json.Marshal(raw)
}

func (i codexPluginMarketplaceInterface) empty() bool {
	return i.DisplayName == "" && len(i.Extra) == 0
}

type codexMarketplacePlugin struct {
	Name     string
	Source   codexMarketplacePluginSource
	Policy   codexMarketplacePluginPolicy
	Category string
	Extra    map[string]json.RawMessage
}

func (p *codexMarketplacePlugin) UnmarshalJSON(data []byte) error {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if v, ok := raw["name"]; ok {
		if err := json.Unmarshal(v, &p.Name); err != nil {
			return fmt.Errorf("name: %w", err)
		}
		delete(raw, "name")
	}
	if v, ok := raw["source"]; ok {
		if err := json.Unmarshal(v, &p.Source); err != nil {
			return fmt.Errorf("source: %w", err)
		}
		delete(raw, "source")
	}
	if v, ok := raw["policy"]; ok {
		if err := json.Unmarshal(v, &p.Policy); err != nil {
			return fmt.Errorf("policy: %w", err)
		}
		delete(raw, "policy")
	}
	if v, ok := raw["category"]; ok {
		if err := json.Unmarshal(v, &p.Category); err != nil {
			return fmt.Errorf("category: %w", err)
		}
		delete(raw, "category")
	}
	p.Extra = raw
	return nil
}

func (p codexMarketplacePlugin) MarshalJSON() ([]byte, error) {
	raw := cloneRawMessages(p.Extra)
	if p.Name != "" {
		data, err := json.Marshal(p.Name)
		if err != nil {
			return nil, err
		}
		raw["name"] = data
	}
	if !p.Source.empty() {
		data, err := json.Marshal(p.Source)
		if err != nil {
			return nil, err
		}
		raw["source"] = data
	}
	if !p.Policy.empty() {
		data, err := json.Marshal(p.Policy)
		if err != nil {
			return nil, err
		}
		raw["policy"] = data
	}
	if p.Category != "" {
		data, err := json.Marshal(p.Category)
		if err != nil {
			return nil, err
		}
		raw["category"] = data
	}
	return json.Marshal(raw)
}

func (p codexMarketplacePlugin) matchesDesired(desired codexMarketplacePlugin) bool {
	return p.Name == desired.Name &&
		p.Source.matches(desired.Source) &&
		p.Policy.Installation == desired.Policy.Installation &&
		p.Policy.Authentication == desired.Policy.Authentication &&
		p.Category == desired.Category
}

type codexMarketplacePluginSource struct {
	Shorthand string
	Source    string
	Path      string
	Extra     map[string]json.RawMessage
}

func (s *codexMarketplacePluginSource) UnmarshalJSON(data []byte) error {
	var shorthand string
	if err := json.Unmarshal(data, &shorthand); err == nil {
		s.Shorthand = shorthand
		return nil
	}

	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if v, ok := raw["source"]; ok {
		if err := json.Unmarshal(v, &s.Source); err != nil {
			return fmt.Errorf("source: %w", err)
		}
		delete(raw, "source")
	}
	if v, ok := raw["path"]; ok {
		if err := json.Unmarshal(v, &s.Path); err != nil {
			return fmt.Errorf("path: %w", err)
		}
		delete(raw, "path")
	}
	s.Extra = raw
	return nil
}

func (s codexMarketplacePluginSource) MarshalJSON() ([]byte, error) {
	if s.Shorthand != "" && s.Source == "" && s.Path == "" && len(s.Extra) == 0 {
		return json.Marshal(s.Shorthand)
	}

	raw := cloneRawMessages(s.Extra)
	if s.Source != "" {
		data, err := json.Marshal(s.Source)
		if err != nil {
			return nil, err
		}
		raw["source"] = data
	}
	if s.Path != "" {
		data, err := json.Marshal(s.Path)
		if err != nil {
			return nil, err
		}
		raw["path"] = data
	}
	return json.Marshal(raw)
}

func (s codexMarketplacePluginSource) empty() bool {
	return s.Shorthand == "" && s.Source == "" && s.Path == "" && len(s.Extra) == 0
}

func (s codexMarketplacePluginSource) matches(desired codexMarketplacePluginSource) bool {
	if s.Shorthand != "" {
		return desired.Source == "local" && s.Shorthand == desired.Path
	}
	return s.Source == desired.Source && s.Path == desired.Path
}

func (s codexMarketplacePluginSource) matchesLocalPath(path string) bool {
	if s.Shorthand != "" {
		return s.Shorthand == path
	}
	return s.Source == "local" && s.Path == path
}

type codexMarketplacePluginPolicy struct {
	Installation   string
	Authentication string
	Extra          map[string]json.RawMessage
}

func (p *codexMarketplacePluginPolicy) UnmarshalJSON(data []byte) error {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if v, ok := raw["installation"]; ok {
		if err := json.Unmarshal(v, &p.Installation); err != nil {
			return fmt.Errorf("installation: %w", err)
		}
		delete(raw, "installation")
	}
	if v, ok := raw["authentication"]; ok {
		if err := json.Unmarshal(v, &p.Authentication); err != nil {
			return fmt.Errorf("authentication: %w", err)
		}
		delete(raw, "authentication")
	}
	p.Extra = raw
	return nil
}

func (p codexMarketplacePluginPolicy) MarshalJSON() ([]byte, error) {
	raw := cloneRawMessages(p.Extra)
	if p.Installation != "" {
		data, err := json.Marshal(p.Installation)
		if err != nil {
			return nil, err
		}
		raw["installation"] = data
	}
	if p.Authentication != "" {
		data, err := json.Marshal(p.Authentication)
		if err != nil {
			return nil, err
		}
		raw["authentication"] = data
	}
	return json.Marshal(raw)
}

func (p codexMarketplacePluginPolicy) empty() bool {
	return p.Installation == "" && p.Authentication == "" && len(p.Extra) == 0
}

func cloneRawMessages(in map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(in)+4)
	for key, value := range in {
		out[key] = append(json.RawMessage(nil), value...)
	}
	return out
}

func desiredCodexMarketplacePlugin(sourcePath string) codexMarketplacePlugin {
	return codexMarketplacePlugin{
		Name: "hunkyard",
		Source: codexMarketplacePluginSource{
			Source: "local",
			Path:   sourcePath,
		},
		Policy: codexMarketplacePluginPolicy{
			Installation:   "INSTALLED_BY_DEFAULT",
			Authentication: "ON_INSTALL",
		},
		Category: "Developer Tools",
	}
}

//nolint:gocyclo // marketplace read-merge-write has inherent branching for force/exists/valid/changed
func installCodexPluginMarketplace(path, sourcePath string, force bool) (string, error) {
	existing := codexPluginMarketplace{}
	changed := false
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &existing); err != nil {
			if !force {
				return "", fmt.Errorf("%s contains invalid JSON - use --force to overwrite", path)
			}
			existing = codexPluginMarketplace{}
			changed = true
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}

	marketplaceName := existing.Name
	if marketplaceName == "" {
		marketplaceName = "local"
		existing.Name = "local"
		changed = true
	}
	if validated, err := validCodexPluginSegment(marketplaceName, "Codex marketplace name"); err != nil {
		if !force {
			return "", err
		}
		marketplaceName = "local"
		existing.Name = "local"
		changed = true
	} else {
		marketplaceName = validated
	}
	if strings.TrimSpace(existing.Interface.DisplayName) == "" {
		existing.Interface.DisplayName = "Local Plugins"
		changed = true
	}

	entry := desiredCodexMarketplacePlugin(sourcePath)
	next := make([]codexMarketplacePlugin, 0, len(existing.Plugins)+1)
	found := false
	for _, plugin := range existing.Plugins {
		if plugin.Name != "hunkyard" {
			next = append(next, plugin)
			continue
		}

		if found {
			changed = true
			continue
		}
		found = true

		if !force && plugin.matchesDesired(entry) {
			next = append(next, plugin)
			continue
		}
		next = append(next, entry)
		changed = true
	}

	if !found {
		next = append(next, entry)
		changed = true
	}
	if !changed {
		fmt.Printf("  Skipped:   %s (Hunkyard plugin already registered, use --force to overwrite)\n", path)
		return marketplaceName, nil
	}
	existing.Plugins = next
	return marketplaceName, writeCodexPluginMarketplace(path, existing)
}

func writeCodexPluginMarketplace(path string, marketplace codexPluginMarketplace) error {
	data, err := json.MarshalIndent(marketplace, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding %s: %w", path, err)
	}
	if err := atomicWriteFile(path, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	fmt.Printf("  Installed: %s\n", path)
	return nil
}

func codexHome(home string) string {
	if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
		if home == "" || samePath(home, currentUserHome()) {
			return env
		}
	}
	return filepath.Join(home, ".codex")
}

func currentUserHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return absA == absB
}

const codexPluginEmbeddedPrefix = "integrations/codex/plugin/hunkyard/"

//nolint:unparam // global is passed for symmetry with other install* funcs; activation always targets ~/.codex
func installCodexPluginActivation(home, marketplaceName string) error {
	if marketplaceName == "" {
		marketplaceName = "local"
	}
	marketplaceName, err := validCodexPluginSegment(marketplaceName, "Codex marketplace name")
	if err != nil {
		return err
	}

	version, err := codexPluginEmbeddedManifestVersion()
	if err != nil {
		return err
	}

	codexRoot := codexHome(home)
	cacheBase := filepath.Join(codexRoot, "plugins", "cache")
	cacheRoot := filepath.Join(cacheBase, marketplaceName, "hunkyard", version)
	if err := requirePathWithin(cacheBase, cacheRoot); err != nil {
		return err
	}
	if err := copyCodexPluginCacheFromEmbedded(cacheRoot); err != nil {
		return fmt.Errorf("installing Codex plugin cache: %w", err)
	}
	fmt.Printf("  Installed: %s\n", cacheRoot)

	configPath := filepath.Join(codexRoot, "config.toml")
	if err := installCodexPluginConfig(configPath, "hunkyard@"+marketplaceName); err != nil {
		return err
	}
	return nil
}

func codexPluginManifestVersion(sourceRoot string) (string, error) {
	data, err := os.ReadFile(filepath.Join(sourceRoot, ".codex-plugin", "plugin.json"))
	if err != nil {
		return "", fmt.Errorf("reading Codex plugin manifest: %w", err)
	}
	return codexPluginManifestVersionFromBytes(data)
}

func codexPluginEmbeddedManifestVersion() (string, error) {
	data, err := integrationsFS.ReadFile(codexPluginEmbeddedPrefix + ".codex-plugin/plugin.json")
	if err != nil {
		return "", fmt.Errorf("reading embedded Codex plugin manifest: %w", err)
	}
	return codexPluginManifestVersionFromBytes(data)
}

func codexPluginManifestVersionFromBytes(data []byte) (string, error) {
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", fmt.Errorf("parsing Codex plugin manifest: %w", err)
	}
	if manifest.Version != "" {
		return validCodexPluginSegment(manifest.Version, "Codex plugin version")
	}
	return "local", nil
}

func copyCodexPluginCacheFromEmbedded(dst string) error {
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	for _, f := range integrationMap["codex-plugin"] {
		rel, ok := strings.CutPrefix(f.source, codexPluginEmbeddedPrefix)
		if !ok {
			return fmt.Errorf("embedded plugin source %s is outside %s", f.source, codexPluginEmbeddedPrefix)
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if err := requirePathWithin(dst, target); err != nil {
			return err
		}
		data, err := integrationsFS.ReadFile(f.source)
		if err != nil {
			return fmt.Errorf("reading embedded plugin file %s: %w", f.source, err)
		}
		if err := atomicWriteFile(target, data, 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", target, err)
		}
	}
	return nil
}

func validCodexPluginSegment(value, label string) (string, error) {
	if value == "" {
		return "", fmt.Errorf("%s must not be empty", label)
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return "", fmt.Errorf("%s %q must contain only ASCII letters, digits, `_`, and `-`", label, value)
	}
	return value, nil
}

func requirePathWithin(base, target string) error {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return fmt.Errorf("checking cache path: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("cache path %s escapes %s", target, base)
	}
	return nil
}

func installCodexPluginConfig(path, pluginKey string) error {
	readPath, writePath, err := resolveSymlinkWritePath(path)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", path, err)
	}

	data, err := os.ReadFile(readPath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("reading %s: %w", readPath, err)
	}
	perm := os.FileMode(0o600)
	if info, statErr := os.Stat(readPath); statErr == nil {
		perm = info.Mode().Perm()
	} else if !os.IsNotExist(statErr) {
		return fmt.Errorf("stat %s: %w", readPath, statErr)
	}
	next := upsertCodexPluginConfig(string(data), pluginKey)
	if string(data) == next {
		fmt.Printf("  Skipped:   %s (Codex plugin already enabled)\n", path)
		return nil
	}
	if err := atomicWriteFile(writePath, []byte(next), perm); err != nil {
		return fmt.Errorf("writing %s: %w", writePath, err)
	}
	fmt.Printf("  Installed: %s\n", path)
	return nil
}

func resolveSymlinkWritePath(path string) (readPath, writePath string, err error) {
	root := path
	if abs, absErr := filepath.Abs(path); absErr == nil {
		root = abs
	}
	current := root
	seen := map[string]bool{}
	for {
		info, err := os.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				return current, current, nil
			}
			return "", "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return current, current, nil
		}
		if seen[current] {
			return "", "", fmt.Errorf("symlink cycle at %s", current)
		}
		seen[current] = true
		target, err := os.Readlink(current)
		if err != nil {
			return "", "", err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(current), target)
		}
		current = filepath.Clean(target)
	}
}

func upsertCodexPluginConfig(raw, pluginKey string) string {
	raw = upsertTomlBool(raw, "features", "plugins", true)
	raw = upsertTomlBool(raw, "features", "hooks", true)
	raw = upsertTomlBool(raw, "features", "plugin_hooks", true)
	return upsertTomlBool(raw, fmt.Sprintf("plugins.%q", pluginKey), "enabled", true)
}

//nolint:unparam // value is always true today, but the function is designed for general TOML bool upsert
func upsertTomlBool(raw, table, key string, value bool) string {
	header := fmt.Sprintf("[%s]", table)
	replacement := fmt.Sprintf("%s = %t", key, value)
	if raw != "" && !strings.HasSuffix(raw, "\n") {
		raw += "\n"
	}

	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		if !tomlTableMatches(line, table) {
			continue
		}

		end := len(lines)
		for j := i + 1; j < len(lines); j++ {
			if _, ok := tomlTableName(lines[j]); ok {
				end = j
				break
			}
		}
		for j := i + 1; j < end; j++ {
			if tomlKeyIs(lines[j], key) {
				lines[j] = leadingWhitespace(lines[j]) + replacement
				return ensureTrailingNewline(strings.Join(lines, "\n"))
			}
		}

		insert := end
		for insert > i+1 && strings.TrimSpace(lines[insert-1]) == "" {
			insert--
		}
		next := make([]string, 0, len(lines)+1)
		next = append(next, lines[:insert]...)
		next = append(next, replacement)
		next = append(next, lines[insert:]...)
		return ensureTrailingNewline(strings.Join(next, "\n"))
	}

	if strings.TrimSpace(raw) == "" {
		return header + "\n" + replacement + "\n"
	}
	return raw + "\n" + header + "\n" + replacement + "\n"
}

func tomlTableMatches(line, table string) bool {
	name, array, ok := tomlTableHeader(line)
	return ok && !array && name == table
}

func tomlTableName(line string) (string, bool) {
	name, _, ok := tomlTableHeader(line)
	return name, ok
}

func tomlTableHeader(line string) (name string, array bool, ok bool) {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "[[") {
		end := strings.Index(trimmed, "]]")
		if end <= 2 {
			return "", false, false
		}
		rest := strings.TrimSpace(trimmed[end+2:])
		if rest != "" && !strings.HasPrefix(rest, "#") {
			return "", false, false
		}
		return strings.TrimSpace(trimmed[2:end]), true, true
	}
	if !strings.HasPrefix(trimmed, "[") {
		return "", false, false
	}
	end := strings.IndexByte(trimmed, ']')
	if end <= 1 {
		return "", false, false
	}
	rest := strings.TrimSpace(trimmed[end+1:])
	if rest != "" && !strings.HasPrefix(rest, "#") {
		return "", false, false
	}
	return strings.TrimSpace(trimmed[1:end]), false, true
}

func tomlKeyIs(line, key string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return false
	}
	return trimmed == key || strings.HasPrefix(trimmed, key+" ") || strings.HasPrefix(trimmed, key+"=")
}

func leadingWhitespace(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[:i]
}

func ensureTrailingNewline(s string) string {
	if strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

// printUniqueHints prints each hint once, in the order it first appeared.
func printUniqueHints(hints []string) {
	seen := make(map[string]bool)
	for _, hint := range hints {
		if seen[hint] {
			continue
		}
		seen[hint] = true
		fmt.Printf("  %s\n", hint)
	}
}
