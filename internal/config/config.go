package config

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

type Config struct {
	Port                   int                    `json:"port,omitempty"`
	Host                   string                 `json:"host,omitempty"`
	PublicURL              string                 `json:"public_url,omitempty"`
	NoOpen                 bool                   `json:"no_open,omitempty"`
	OpenCmd                string                 `json:"open_cmd,omitempty"`
	Quiet                  bool                   `json:"quiet,omitempty"`
	Output                 string                 `json:"output,omitempty"`
	Author                 string                 `json:"author,omitempty"`
	BaseBranch             string                 `json:"base_branch,omitempty"`
	IgnorePatterns         []string               `json:"ignore_patterns,omitempty"`
	AutoViewedPatterns     []string               `json:"auto_viewed_patterns,omitempty"`
	RiskPatterns           []string               `json:"risk_patterns,omitempty"`
	DefaultMarkdownView    string                 `json:"default_markdown_view,omitempty"`
	NoIntegrationCheck     bool                   `json:"no_integration_check,omitempty"`
	NoUpdateCheck          bool                   `json:"no_update_check,omitempty"`
	Telemetry              bool                   `json:"telemetry,omitempty"`
	TelemetryModelRequests bool                   `json:"telemetry_model_requests,omitempty"`
	AgentCmd               string                 `json:"agent_cmd,omitempty"`
	PreferencesMaintenance PreferencesMaintenance `json:"preferences_maintenance,omitempty"`
	PreferencesAdviser     PreferencesAdviser     `json:"preferences_adviser,omitzero"`
	PreferencesDelivery    string                 `json:"preferences_delivery,omitempty"`
	// agent reads a pack with pack show), "push" (matched to each prompt
	// and sent with it), "intent" / "intent-model" (the pull index, plus
	// the rules of the prompt's request type as that arm gives it, pushed),
	// or "rerank" / "past-prompts" (the pull index, plus the pack and
	// personal rules that arm scores relevant to the prompt, beside the
	// matching rules not known to be rarely needed).
	// Global-only.
	PreferencesPackDelivery string   `json:"preferences_pack_delivery,omitempty"`
	PreferencesPackShadow   []string `json:"preferences_pack_shadow,omitempty"`
	// PreferencesStandingRules is how many of the rules judged relevant most
	// often go to the agent at the start of every context. Global-only; 0
	// sends none, and unset sends none without PreferencesRuleLearning.
	PreferencesStandingRules *int `json:"preferences_standing_rules,omitempty"`
	// PreferencesRuleLearning keeps the user's prompts, has their own model
	// CLI judge which rules those needed, and sends rules by that.
	// Global-only: a repository must not start sending prompts to a model.
	PreferencesRuleLearning bool              `json:"preferences_rule_learning,omitempty"`
	ReviewSuggestions       string            `json:"review_suggestions,omitempty"`
	RestatePromptWords      int               `json:"restate_prompt_words,omitempty"`
	PlanApproveMode         string            `json:"plan_approve_mode,omitempty"`
	CleanupOnApprove        *bool             `json:"cleanup_on_approve,omitempty"`
	AutoUpdate              *bool             `json:"auto_update,omitempty"`
	NotifyOnRoundReady      *bool             `json:"notify_on_round_ready,omitempty"`
	DisableStats            bool              `json:"disable_stats,omitempty"`
	StaleReviewDays         *int              `json:"stale_review_days,omitempty"`
	IdlePauseMinutes        *int              `json:"idle_pause_minutes,omitempty"`
	CloseOnApproveAfterMs   *int              `json:"close_on_approve_after_ms,omitempty"`
	VCS                     string            `json:"vcs,omitempty"`
	LiveCookie              string            `json:"live_cookie,omitempty"`
	LiveCookieFile          string            `json:"live_cookie_file,omitempty"`
	LiveCDPURL              string            `json:"live_cdp_url,omitempty"`
	Prompts                 map[string]string `json:"prompts,omitempty"`
	Hooks                   map[string]string `json:"hooks,omitempty"`
}

type PreferencesMaintenance struct {
	Host   string     `json:"host,omitempty"`
	Model  string     `json:"model,omitempty"`
	Effort string     `json:"effort,omitempty"`
	Polish AutoPolish `json:"polish,omitzero"`
}

var preferencesMaintenanceDefaults = map[string]PreferencesMaintenance{
	"claude": {Model: "claude-opus-5-6", Effort: "high"},
	"codex":  {Model: "gpt-6.1-sol", Effort: "high"},
}

func (p PreferencesMaintenance) Supported() bool {
	_, ok := preferencesMaintenanceDefaults[p.Host]
	return ok
}

func (p PreferencesMaintenance) Resolved() PreferencesMaintenance {
	defaults, ok := preferencesMaintenanceDefaults[p.Host]
	if !ok {
		return p
	}
	if p.Model == "" {
		p.Model = defaults.Model
	}
	if p.Effort == "" {
		p.Effort = defaults.Effort
	}
	return p
}

func (c Config) AutoUpdateEnabled() bool { return c.AutoUpdate == nil || *c.AutoUpdate }

func (c Config) CleanupOnApproveEnabled() bool {
	if c.CleanupOnApprove != nil {
		return *c.CleanupOnApprove
	}
	return true
}

func (c Config) CloseOnApproveAfterMsEnabled() (ms int, enabled bool) {
	if c.CloseOnApproveAfterMs == nil {
		return 0, false
	}
	if *c.CloseOnApproveAfterMs < 0 {
		return 0, false
	}
	return *c.CloseOnApproveAfterMs, true
}

var PreferencesDeliveryModes = []string{"classic", "ranked"}

var PreferencesPackDeliveryModes = []string{"pull", "push", "intent", "intent-model", "rerank", "past-prompts"}

var PreferencesPackShadowModes = []string{"pull", "push", "intent", "intent-model", "vector-push", "vector-knn", "rerank", "past-prompts", "edit-rate", "missing-step", "file-touch", "unread-diff"}

var ReviewSuggestionModes = []string{"record", "show"}

const DefaultIdlePauseMinutes = 30

func (c Config) IdlePauseMinutesOrDefault() int {
	minutes := DefaultIdlePauseMinutes
	if c.IdlePauseMinutes != nil {
		minutes = *c.IdlePauseMinutes
	}
	if env := os.Getenv("HUNKYARD_IDLE_PAUSE_MINUTES"); env != "" {
		if n, err := strconv.Atoi(env); err == nil {
			minutes = n
		}
	}
	return max(minutes, 0)
}

const DefaultStaleReviewDays = 14

func (c Config) StaleReviewDaysOrDefault() int {
	if c.StaleReviewDays == nil || *c.StaleReviewDays < 1 {
		return DefaultStaleReviewDays
	}
	return *c.StaleReviewDays
}

func (c Config) NotifyOnRoundReadyEnabled() bool {
	if c.NotifyOnRoundReady != nil {
		return *c.NotifyOnRoundReady
	}
	return false
}

func (c Config) String() string {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(data) + "\n"
}

func DefaultConfigString() string {
	return defaultConfig().String()
}

func defaultConfig() generatedConfig {
	return generatedConfig{
		Port:       0,
		Host:       "0.0.0.0",
		NoOpen:     false,
		OpenCmd:    "",
		Quiet:      false,
		Output:     "",
		Author:     "",
		BaseBranch: "",
		IgnorePatterns: []string{
			"*.lock",
			"*.min.js",
			"*.min.css",
			".hunkyard/",
		},
		AutoViewedPatterns:  []string{},
		DefaultMarkdownView: "",
		AgentCmd:            "",
		PlanApproveMode:     "",
		CleanupOnApprove:    true,
		NotifyOnRoundReady:  false,
		StaleReviewDays:     DefaultStaleReviewDays,
		VCS:                 "",
		Prompts:             map[string]string{},
		Hooks:               map[string]string{},
	}
}

// Like Config but without omitempty, so all keys appear in output.
type generatedConfig struct {
	Port                int      `json:"port"`
	Host                string   `json:"host"`
	PublicURL           string   `json:"public_url"`
	NoOpen              bool     `json:"no_open"`
	OpenCmd             string   `json:"open_cmd"`
	Quiet               bool     `json:"quiet"`
	Output              string   `json:"output"`
	Author              string   `json:"author"`
	BaseBranch          string   `json:"base_branch"`
	IgnorePatterns      []string `json:"ignore_patterns"`
	AutoViewedPatterns  []string `json:"auto_viewed_patterns"`
	DefaultMarkdownView string   `json:"default_markdown_view"`
	NoIntegrationCheck  bool     `json:"no_integration_check"`
	NoUpdateCheck       bool     `json:"no_update_check"`
	DisableStats        bool     `json:"disable_stats"`
	AgentCmd            string   `json:"agent_cmd"`
	PlanApproveMode     string   `json:"plan_approve_mode"`
	CleanupOnApprove    bool     `json:"cleanup_on_approve"`
	NotifyOnRoundReady  bool     `json:"notify_on_round_ready"`
	// StaleReviewDays is included (unlike close_on_approve_after_ms) because
	// scaffolding the default 14 is safe — the sweep already uses that value
	// when the key is unset. close_on_approve_after_ms is omitted because a
	// scaffolded 0 would enable auto-close.
	StaleReviewDays int               `json:"stale_review_days"`
	VCS             string            `json:"vcs"`
	Prompts         map[string]string `json:"prompts"`
	Hooks           map[string]string `json:"hooks"`
}

func (c generatedConfig) String() string {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(data) + "\n"
}

type GeneratedConfig = generatedConfig

type ConfigPresence struct {
	IgnorePatterns     bool
	AutoViewedPatterns bool
	NoOpen             bool
	Quiet              bool
	NoIntegrationCheck bool
	Telemetry          bool
	DisableStats       bool
	CleanupOnApprove   bool
	NotifyOnRoundReady bool
}

var warningsSilenced atomic.Bool

func SilenceWarnings() { warningsSilenced.Store(true) }

func warnf(format string, args ...any) {
	if !warningsSilenced.Load() {
		fmt.Fprintf(os.Stderr, "Warning: "+format+"\n", args...)
	}
}

// What rule learning uses for the settings the user left unset.
const (
	learningPackDelivery  = "past-prompts"
	learningStandingRules = 25
)

// PackDelivery is how prompt-time pack rules reach the agent.
func (c Config) PackDelivery() string {
	if c.PreferencesPackDelivery == "" && c.PreferencesRuleLearning {
		return learningPackDelivery
	}
	return cmp.Or(c.PreferencesPackDelivery, "pull")
}

func (c Config) StandingRules() int {
	switch {
	case c.PreferencesStandingRules != nil:
		return *c.PreferencesStandingRules
	case c.PreferencesRuleLearning:
		return learningStandingRules
	}
	return 0
}

func LoadConfigFile(path string) (Config, ConfigPresence, error) {
	var cfg Config
	var presence ConfigPresence
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, presence, nil
		}
		return cfg, presence, err
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return cfg, presence, fmt.Errorf("parsing %s: %w", path, err)
	}
	_, presence.IgnorePatterns = raw["ignore_patterns"]
	_, presence.AutoViewedPatterns = raw["auto_viewed_patterns"]
	_, presence.NoOpen = raw["no_open"]
	_, presence.Quiet = raw["quiet"]
	_, presence.NoIntegrationCheck = raw["no_integration_check"]
	_, presence.Telemetry = raw["telemetry"]
	_, presence.DisableStats = raw["disable_stats"]
	_, presence.CleanupOnApprove = raw["cleanup_on_approve"]
	_, presence.NotifyOnRoundReady = raw["notify_on_round_ready"]

	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, presence, fmt.Errorf("parsing %s: %w", path, err)
	}
	if !validDefaultMarkdownView(cfg.DefaultMarkdownView) {
		warnf("invalid default_markdown_view %q in %s (want \"diff\" or \"document\"); ignoring", cfg.DefaultMarkdownView, path)
		cfg.DefaultMarkdownView = ""
	}
	if cfg.VCS != "" && cfg.VCS != "git" {
		switch cfg.VCS {
		case "sl", "sapling", "jj", "jujutsu":
			warnf("vcs %q is no longer supported (Sapling and Jujutsu support was removed in v1.0.3); using git (%s)", cfg.VCS, path)
		default:
			warnf("unknown vcs %q in %s (only \"git\" is supported); using git", cfg.VCS, path)
		}
		cfg.VCS = ""
	}
	if cfg.PreferencesDelivery != "" && !slices.Contains(PreferencesDeliveryModes, cfg.PreferencesDelivery) {
		warnf("invalid preferences_delivery %q in %s (want \"classic\" or \"ranked\"); ignoring", cfg.PreferencesDelivery, path)
		cfg.PreferencesDelivery = ""
	}
	if cfg.PreferencesPackDelivery != "" && !slices.Contains(PreferencesPackDeliveryModes, cfg.PreferencesPackDelivery) {
		warnf("invalid preferences_pack_delivery %q in %s (want one of %s); ignoring", cfg.PreferencesPackDelivery, path, strings.Join(PreferencesPackDeliveryModes, ", "))
		cfg.PreferencesPackDelivery = ""
	}
	if cfg.ReviewSuggestions != "" && !slices.Contains(ReviewSuggestionModes, cfg.ReviewSuggestions) {
		warnf("invalid review_suggestions %q in %s (want \"record\" or \"show\"); ignoring", cfg.ReviewSuggestions, path)
		cfg.ReviewSuggestions = ""
	}
	cfg.PreferencesPackShadow = checkedPackShadowModes(cfg.PreferencesPackShadow)
	cfg.PreferencesAdviser = checkedAdviser(cfg.PreferencesAdviser, path)
	cfg.PreferencesMaintenance.Polish = checkedAutoPolish(cfg.PreferencesMaintenance.Polish, path)
	return cfg, presence, nil
}

func checkedPackShadowModes(modes []string) []string {
	var valid []string
	for _, mode := range modes {
		if !slices.Contains(PreferencesPackShadowModes, mode) {
			warnf("invalid preferences_pack_shadow mode %q; want one of %s", mode, strings.Join(PreferencesPackShadowModes, ", "))
			continue
		}
		if !slices.Contains(valid, mode) {
			valid = append(valid, mode)
		}
	}
	if !slices.Contains(valid, "intent-model") && slices.ContainsFunc(valid, func(mode string) bool {
		return slices.Contains([]string{"rerank", "past-prompts", "edit-rate"}, mode)
	}) {
		warnf("preferences_pack_shadow modes rerank, past-prompts and edit-rate record nothing without intent-model, which logs what they score")
	}
	return valid
}

func mergeConfigs(global, project Config, projectPresence ConfigPresence) Config {
	merged := global
	if project.Port != 0 {
		merged.Port = project.Port
	}
	// Security: host is intentionally NOT merged from project config.
	// Repositories cannot override a user's loopback-only listener choice.
	mergePresenceBools(&merged, &project, projectPresence)
	if project.Output != "" {
		merged.Output = project.Output
	}
	if project.Author != "" {
		merged.Author = project.Author
	}
	if project.BaseBranch != "" {
		merged.BaseBranch = project.BaseBranch
	}
	if project.VCS != "" {
		merged.VCS = project.VCS
	}
	if project.LiveCookie != "" {
		merged.LiveCookie = project.LiveCookie
	}
	if project.LiveCookieFile != "" {
		merged.LiveCookieFile = project.LiveCookieFile
	}
	if project.LiveCDPURL != "" {
		merged.LiveCDPURL = project.LiveCDPURL
	}
	// Security: these keys are intentionally NOT merged from project config. They
	// must remain global-only: agent_cmd to
	// prevent untrusted repos from hijacking the agent command; open_cmd to prevent
	// untrusted repos from hijacking browser launches; public_url to prevent a
	// malicious repo's .hunkyard.config.json from redirecting advertised URLs to an
	// attacker-controlled host;
	// plan_approve_mode to prevent a repo from weakening the user's Claude Code
	// permission policy after plan approval;
	// close_on_approve_after_ms so a project repo cannot force the reviewer's
	// tab to auto-close — that's a personal preference, not a repo policy;
	// stale_review_days so a project repo cannot shorten the retention of
	// every other project's reviews; preferences_maintenance and
	// preferences_adviser so a repo cannot choose which model runs, or at
	// what cost; preferences_delivery, preferences_pack_delivery and
	// preferences_standing_rules, which shape what every session's agent is
	// given; preferences_rule_learning, so a repository cannot start sending
	// the user's prompts to a model; review_suggestions and restate_prompt_words,
	// which change what the user reads; no_update_check and auto_update, so a
	// repository cannot decide what gets installed; telemetry, so a
	// repository cannot switch on recording of the user's activity.
	// live_cookie/live_cookie_file/live_cdp_url DO merge from project config — common for local
	// dev auth.
	merged.IgnorePatterns = append(merged.IgnorePatterns, project.IgnorePatterns...)
	merged.AutoViewedPatterns = append(merged.AutoViewedPatterns, project.AutoViewedPatterns...)
	merged.RiskPatterns = append(merged.RiskPatterns, project.RiskPatterns...)
	merged.DefaultMarkdownView = preferProjectString(project.DefaultMarkdownView, merged.DefaultMarkdownView)
	mergeProjectPrompts(&merged, project)
	mergeProjectHooks(&merged, project)
	return merged
}

func mergePresenceBools(merged, project *Config, presence ConfigPresence) {
	if presence.NoOpen {
		merged.NoOpen = project.NoOpen
	}
	if presence.Quiet {
		merged.Quiet = project.Quiet
	}
	if presence.NoIntegrationCheck {
		merged.NoIntegrationCheck = project.NoIntegrationCheck
	}
	if presence.DisableStats {
		merged.DisableStats = project.DisableStats
	}
	if presence.CleanupOnApprove {
		merged.CleanupOnApprove = project.CleanupOnApprove
	}
	if presence.NotifyOnRoundReady {
		merged.NotifyOnRoundReady = project.NotifyOnRoundReady
	}
}

func validDefaultMarkdownView(v string) bool {
	return v == "" || v == "diff" || v == "document"
}

func preferProjectString(project, global string) string {
	if project != "" {
		return project
	}
	return global
}

func mergeProjectPrompts(merged *Config, project Config) {
	if len(project.Prompts) == 0 {
		return
	}
	if merged.Prompts == nil {
		merged.Prompts = make(map[string]string, len(project.Prompts))
	}
	for k, v := range project.Prompts {
		merged.Prompts[k] = v
	}
}

func mergeProjectHooks(merged *Config, project Config) {
	if len(project.Hooks) == 0 {
		return
	}
	if merged.Hooks == nil {
		merged.Hooks = make(map[string]string, len(project.Hooks))
	}
	for k, v := range project.Hooks {
		merged.Hooks[k] = v
	}
}

func LoadConfig(projectDir string) Config { //nolint:gocyclo // Config precedence is kept explicit for auditability.
	global, globalPresence, globalErr := LoadConfigFile(GlobalConfigPath())
	if globalErr != nil {
		warnf("reading global config: %v", globalErr)
	}

	// Skip if same file as global config, e.g. when CWD is home dir.
	var project Config
	var projectPresence ConfigPresence
	projectConfigPath := filepath.Join(projectDir, ".hunkyard.config.json")
	globalAbs, _ := filepath.Abs(GlobalConfigPath())
	projectAbs, _ := filepath.Abs(projectConfigPath)
	if globalAbs != projectAbs {
		var err error
		project, projectPresence, err = LoadConfigFile(projectConfigPath)
		if err != nil {
			warnf("reading project config: %v", err)
		}
		if projectPresence.Telemetry {
			warnf("telemetry in %s is ignored; set it in %s", projectConfigPath, GlobalConfigPath())
		}
	}

	merged := mergeConfigs(global, project, projectPresence)

	if !globalPresence.IgnorePatterns && !projectPresence.IgnorePatterns {
		merged.IgnorePatterns = []string{".hunkyard/"}
	}
	if merged.Host == "" {
		merged.Host = "0.0.0.0"
		if globalErr != nil {
			// The lost settings may include a loopback host, and the API has no
			// authentication.
			merged.Host = "127.0.0.1"
			warnf("until %s is corrected, reviews listen on this computer only (127.0.0.1)", GlobalConfigPath())
		}
	}

	if merged.Author == "" {
		merged.Author = gitUserName()
	}

	return merged
}

func LoadPromptMaps(projectDir string) (global, project map[string]string) {
	globalCfg, _, err := LoadConfigFile(GlobalConfigPath())
	if err != nil {
		warnf("reading global config: %v", err)
	}
	global = globalCfg.Prompts

	projectConfigPath := filepath.Join(projectDir, ".hunkyard.config.json")
	globalAbs, _ := filepath.Abs(GlobalConfigPath())
	projectAbs, _ := filepath.Abs(projectConfigPath)
	if globalAbs != projectAbs {
		projectCfg, _, err := LoadConfigFile(projectConfigPath)
		if err != nil {
			warnf("reading project config: %v", err)
		} else {
			project = projectCfg.Prompts
		}
	}
	// Retired story templates must not block the finish prompt trust gate.
	for _, prompts := range []map[string]string{global, project} {
		delete(prompts, "on_story_generate")
		delete(prompts, "on_finish_unresolved:story")
		delete(prompts, "on_finish_approved:story")
	}
	return global, project
}

func LoadHookMaps(projectDir string) (global, project map[string]string) {
	globalCfg, _, err := LoadConfigFile(GlobalConfigPath())
	if err != nil {
		warnf("reading global config: %v", err)
	}
	global = globalCfg.Hooks

	projectConfigPath := filepath.Join(projectDir, ".hunkyard.config.json")
	globalAbs, _ := filepath.Abs(GlobalConfigPath())
	projectAbs, _ := filepath.Abs(projectConfigPath)
	if globalAbs != projectAbs {
		projectCfg, _, err := LoadConfigFile(projectConfigPath)
		if err != nil {
			warnf("reading project config: %v", err)
		} else {
			project = projectCfg.Hooks
		}
	}
	return global, project
}

func GlobalConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".hunkyard.config.json")
}

// Uses map[string]json.RawMessage to preserve unknown keys.
func SaveGlobalConfig(apply func(m map[string]json.RawMessage) error) error {
	path := GlobalConfigPath()
	if path == "" {
		return fmt.Errorf("cannot determine home directory")
	}

	unlock, err := lockGlobalConfig(path)
	if err != nil {
		return err
	}
	defer unlock()

	target, err := atomicfile.LinkTarget(path)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", path, err)
	}
	raw := make(map[string]json.RawMessage)
	if data, err := os.ReadFile(target); err == nil {
		if err := json.Unmarshal(data, &raw); err != nil {
			return fmt.Errorf("parsing %s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("reading %s: %w", path, err)
	}

	if err := apply(raw); err != nil {
		return err
	}

	data, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling config: %w", err)
	}
	data = append(data, '\n')
	// A crash in the middle of a plain write would truncate the global config.
	return AtomicWriteFile(target, data, 0o600)
}

func lockGlobalConfig(path string) (func(), error) {
	return LockFile(filepath.Join(filepath.Dir(path), ".hunkyard", "locks", "config.lock"))
}

// LockFile waits up to 5 seconds for other processes and returns the release.
func LockFile(lockPath string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, fmt.Errorf("creating the lock folder: %w", err)
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", lockPath, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	backoff := 50 * time.Millisecond
	for {
		if err := flockExclusiveNB(f); err == nil {
			return func() {
				_ = funlock(f)
				_ = f.Close()
			}, nil
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, fmt.Errorf("could not acquire lock on %s within 5s", lockPath)
		}
		time.Sleep(backoff)
		if backoff < 500*time.Millisecond {
			backoff *= 2
		}
	}
}

func gitUserName() string {
	out, err := exec.Command("git", "config", "user.name").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func MatchPattern(pattern, path string) bool {
	// Patterns are POSIX-style ("dir/", "path/*.ext"). On Windows incoming
	// paths may carry backslashes (raw output from filepath.WalkDir / Rel);
	// normalize so the matcher behaves identically across platforms.
	path = filepath.ToSlash(path)

	if strings.HasSuffix(pattern, "/") {
		prefix := pattern
		return strings.HasPrefix(path, prefix) || strings.Contains(path, "/"+prefix)
	}

	if strings.Contains(pattern, "/") {
		matched, _ := filepath.Match(pattern, path)
		return matched
	}

	filename := filepath.Base(path)
	matched, _ := filepath.Match(pattern, filename)
	return matched
}

func FilterIgnored(files []vcs.FileChange, patterns []string) []vcs.FileChange {
	if len(patterns) == 0 {
		return files
	}
	var result []vcs.FileChange
	for _, f := range files {
		ignored := false
		for _, p := range patterns {
			if MatchPattern(p, f.Path) {
				ignored = true
				break
			}
		}
		if !ignored {
			result = append(result, f)
		}
	}
	return result
}

func FilterPathsIgnored(paths []string, patterns []string) []string {
	return filterPathsIgnored(paths, patterns)
}

func filterPathsIgnored(paths []string, patterns []string) []string {
	if len(patterns) == 0 {
		return paths
	}
	var result []string
	for _, p := range paths {
		ignored := false
		for _, pat := range patterns {
			if MatchPattern(pat, p) {
				ignored = true
				break
			}
		}
		if !ignored {
			result = append(result, p)
		}
	}
	return result
}
