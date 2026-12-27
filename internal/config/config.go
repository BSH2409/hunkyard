package config

import (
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

	"github.com/BSH2409/hunkyard/internal/vcs"
)

// Config holds all configuration values from config files.
type Config struct {
	Port               int      `json:"port,omitempty"`
	Host               string   `json:"host,omitempty"`       // listen host (default 0.0.0.0)
	PublicURL          string   `json:"public_url,omitempty"` // advertised base URL (global-only; e.g. tailscale serve)
	NoOpen             bool     `json:"no_open,omitempty"`
	OpenCmd            string   `json:"open_cmd,omitempty"`
	Quiet              bool     `json:"quiet,omitempty"`
	Output             string   `json:"output,omitempty"`
	Author             string   `json:"author,omitempty"`
	BaseBranch         string   `json:"base_branch,omitempty"`
	IgnorePatterns     []string `json:"ignore_patterns,omitempty"`
	AutoViewedPatterns []string `json:"auto_viewed_patterns,omitempty"`
	// RiskPatterns adds path globs that the review's "By risk" file order
	// treats as sensitive (on top of built-in ones such as **/auth/**).
	// Unioned across global and project config.
	RiskPatterns []string `json:"risk_patterns,omitempty"`
	// DefaultMarkdownView selects the initial view for files that support
	// document view (markdown with the Document/Diff toggle) in git mode.
	// Allowed values: "diff" | "document". Empty (unset) keeps today's
	// behavior: diff in git mode, document in file mode. Project overrides
	// global (scalar, not unioned). No CLI flag.
	DefaultMarkdownView string `json:"default_markdown_view,omitempty"`
	NoIntegrationCheck  bool   `json:"no_integration_check,omitempty"`
	NoUpdateCheck       bool   `json:"no_update_check,omitempty"`
	// Telemetry turns on the local usage log under ~/.hunkyard/telemetry.
	// Global-only: a repository must not switch on recording for the user.
	Telemetry bool `json:"telemetry,omitempty"`
	// TelemetryModelRequests opts in to the Codex model-attempt hook.
	TelemetryModelRequests bool   `json:"telemetry_model_requests,omitempty"`
	AgentCmd               string `json:"agent_cmd,omitempty"`
	// PreferencesMaintenance chooses the model CLI that consolidates learned
	// preferences. Global-only: a repository must not choose which model
	// runs, or at what cost.
	PreferencesMaintenance PreferencesMaintenance `json:"preferences_maintenance,omitempty"`
	// PreferencesAdviser chooses the model CLI the Preference Yard's auto
	// resolve and polish run. Global-only, for the same reason.
	PreferencesAdviser PreferencesAdviser `json:"preferences_adviser,omitzero"`
	// PreferencesDelivery chooses how preference rules reach the agent:
	// "ranked" (the default) or "classic". Global-only.
	PreferencesDelivery string `json:"preferences_delivery,omitempty"`
	// PreferencesPackDelivery chooses how prompt-time pack rules reach the
	// agent: "pull" (the default: an index of packs at session start, the
	// agent reads a pack with pack show), "push" (matched to each prompt
	// and sent with it), "intent" / "intent-model" (the pull index, plus
	// the rules of the prompt's request type as that arm gives it, pushed),
	// or "intent-personal" / "rerank" (the pull index, plus the pack and
	// personal rules that arm scores relevant to the prompt).
	// Global-only.
	PreferencesPackDelivery string   `json:"preferences_pack_delivery,omitempty"`
	PreferencesPackShadow   []string `json:"preferences_pack_shadow,omitempty"`
	// PreferencesStandingRules is how many of the rules judged relevant most
	// often go to the agent at the start of every context. Global-only; 0,
	// the default, sends none.
	PreferencesStandingRules int `json:"preferences_standing_rules,omitempty"`
	// ReviewSuggestions is "show" to tell the user, after the agent pushes,
	// how much of the branch they have not opened in Hunkyard, or "record"
	// to only count when it would. Global-only; empty does neither.
	ReviewSuggestions string `json:"review_suggestions,omitempty"`
	// RestatePromptWords is the prompt length in words from which the agent
	// is asked to open with the requests it understood, in engineering
	// terms. Global-only; 0, the default, never asks.
	RestatePromptWords int `json:"restate_prompt_words,omitempty"`
	// PlanApproveMode selects the Claude Code permission mode after a plan-hook
	// approval. Global-only so a repository cannot weaken a user's permission
	// policy. Empty leaves Claude Code's current behavior unchanged.
	PlanApproveMode  string `json:"plan_approve_mode,omitempty"`
	CleanupOnApprove *bool  `json:"cleanup_on_approve,omitempty"`
	// NotifyOnRoundReady controls desktop notifications when a review round
	// becomes ready for the human. Defaults to false when unset (opt-in).
	NotifyOnRoundReady *bool `json:"notify_on_round_ready,omitempty"`
	DisableStats       bool  `json:"disable_stats,omitempty"`
	// StaleReviewDays is global-only because the background sweep deletes
	// reviews from every project, not just the current one.
	StaleReviewDays *int `json:"stale_review_days,omitempty"`
	// IdlePauseMinutes is how long a review may sit with no activity before
	// its daemon pauses (frees its port and exits, resumable). Global-only so
	// a project repo cannot pause every review early; zero or negative
	// disables pausing.
	IdlePauseMinutes *int `json:"idle_pause_minutes,omitempty"`
	// CloseOnApproveAfterMs, when set, auto-closes the review tab this many
	// milliseconds after an Approve. Global-only (like open_cmd/agent_cmd) so
	// a project repo cannot force tabs to close. Nil means disabled; the CLI
	// treats negative values as disabled too (see CloseOnApproveAfterMsEnabled).
	CloseOnApproveAfterMs *int              `json:"close_on_approve_after_ms,omitempty"`
	VCS                   string            `json:"vcs,omitempty"` // VCS backend: "git" (the only backend; other values warn at load)
	LiveCookie            string            `json:"live_cookie,omitempty"`
	LiveCookieFile        string            `json:"live_cookie_file,omitempty"`
	LiveCDPURL            string            `json:"live_cdp_url,omitempty"`
	Prompts               map[string]string `json:"prompts,omitempty"`
	// Hooks are shell commands/scripts executed at the same finish lifecycle
	// points as prompt templates (on_finish_unresolved / on_finish_approved,
	// optionally mode-suffixed :files/:diff/:live/:preview). Values use the
	// inline:/file: forms like prompts, but resolve to an executable instead of
	// template text. Project-level hooks are gated by the same trust flow as
	// project prompts (they run arbitrary code).
	Hooks map[string]string `json:"hooks,omitempty"`
}

// CleanupOnApproveEnabled returns whether review files should be cleaned up
// when a review is approved. Defaults to true if not explicitly set.
// PreferencesMaintenance selects the host, model and effort for automatic
// preference maintenance. An empty Host disables it, and auto polish with
// it.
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

// Supported reports whether Host names a CLI Hunkyard knows how to run.
func (p PreferencesMaintenance) Supported() bool {
	_, ok := preferencesMaintenanceDefaults[p.Host]
	return ok
}

// Resolved fills the per-host default model and effort.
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

func (c Config) CleanupOnApproveEnabled() bool {
	if c.CleanupOnApprove != nil {
		return *c.CleanupOnApprove
	}
	return true
}

// CloseOnApproveAfterMsEnabled reports whether auto-close-after-approve is
// enabled and, if so, the configured delay in milliseconds. Disabled when the
// key is absent (nil) or set to a negative value.
func (c Config) CloseOnApproveAfterMsEnabled() (ms int, enabled bool) {
	if c.CloseOnApproveAfterMs == nil {
		return 0, false
	}
	if *c.CloseOnApproveAfterMs < 0 {
		return 0, false
	}
	return *c.CloseOnApproveAfterMs, true
}

// PreferencesDeliveryModes are the values preferences_delivery accepts.
var PreferencesDeliveryModes = []string{"classic", "ranked"}

// PreferencesPackDeliveryModes are the values preferences_pack_delivery accepts.
var PreferencesPackDeliveryModes = []string{"pull", "push", "intent", "intent-model", "intent-personal", "rerank"}

var PreferencesPackShadowModes = []string{"pull", "push", "intent", "intent-model", "vector-push", "vector-knn", "rerank", "past-prompts", "intent-personal", "intent-rerank", "edit-rate", "missing-step", "file-touch", "unread-diff"}

// ReviewSuggestionModes are the values review_suggestions accepts.
var ReviewSuggestionModes = []string{"record", "show"}

// DefaultIdlePauseMinutes is the idle time before a review pauses when
// idle_pause_minutes is unset.
const DefaultIdlePauseMinutes = 30

// IdlePauseMinutesOrDefault resolves the idle time before a review pauses:
// HUNKYARD_IDLE_PAUSE_MINUTES (tests, one-off runs), then the global config,
// then DefaultIdlePauseMinutes. Zero means pausing is disabled.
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

// DefaultStaleReviewDays is the background sweep age when stale_review_days is unset.
const DefaultStaleReviewDays = 14

// StaleReviewDaysOrDefault returns the idle age in days after which the
// background sweep deletes a review. Unset or non-positive values fall back to
// DefaultStaleReviewDays.
func (c Config) StaleReviewDaysOrDefault() int {
	if c.StaleReviewDays == nil || *c.StaleReviewDays < 1 {
		return DefaultStaleReviewDays
	}
	return *c.StaleReviewDays
}

// NotifyOnRoundReadyEnabled returns whether desktop notifications should fire
// when a review round becomes ready. Defaults to false if not explicitly set.
func (c Config) NotifyOnRoundReadyEnabled() bool {
	if c.NotifyOnRoundReady != nil {
		return *c.NotifyOnRoundReady
	}
	return false
}

// String returns a human-readable JSON representation of the resolved config.
func (c Config) String() string {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(data) + "\n"
}

// DefaultConfigString returns a JSON template with all config keys present.
func DefaultConfigString() string {
	return defaultConfig().String()
}

// defaultConfig returns a config template with all keys present.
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

// generatedConfig is like Config but without omitempty, so all keys appear in output.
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

// GeneratedConfig is the printable default config template.
type GeneratedConfig = generatedConfig

// ConfigPresence tracks which fields were explicitly present in a JSON config file.
// This allows distinguishing "not set" from "explicitly set to empty/zero".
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

// SilenceWarnings keeps what is wrong with a config file off stderr, for a
// full-screen menu that shows it itself.
func SilenceWarnings() { warningsSilenced.Store(true) }

func warnf(format string, args ...any) {
	if !warningsSilenced.Load() {
		fmt.Fprintf(os.Stderr, "Warning: "+format+"\n", args...)
	}
}

// LoadConfigFile reads and parses a single JSON config file.
// Returns a zero Config and empty presence if the file doesn't exist.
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

	// Detect which keys are explicitly present in the JSON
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
		return slices.Contains([]string{"rerank", "past-prompts", "intent-personal", "intent-rerank", "edit-rate"}, mode)
	}) {
		warnf("preferences_pack_shadow modes rerank, past-prompts, intent-personal, intent-rerank and edit-rate record nothing without intent-model, which logs what they score")
	}
	return valid
}

// mergeConfigs merges project config on top of global config.
// Non-zero project values override global. Bool fields use presence tracking
// so that project config `no_open: false` can override global `no_open: true`.
// Ignore patterns are unioned.
func mergeConfigs(global, project Config, projectPresence ConfigPresence) Config {
	merged := global
	if project.Port != 0 {
		merged.Port = project.Port
	}
	// Security: host is intentionally NOT merged from project config.
	// Repositories cannot override a user's loopback-only listener choice.
	// Use global config, --host, or HUNKYARD_HOST instead.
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
	// Security: agent_cmd, public_url, open_cmd,
	// plan_approve_mode, and close_on_approve_after_ms are intentionally NOT merged from project
	// config. They must remain global-only: agent_cmd to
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
	// given; review_suggestions and restate_prompt_words,
	// which change what the user reads; no_update_check, so a
	// repository cannot turn the user's update checks on or off; telemetry, so a
	// repository cannot switch on recording of the user's activity.
	// live_cookie/live_cookie_file/live_cdp_url DO merge from project config — common for local
	// dev auth. Prefer live_cookie_file pointing at a gitignored path (e.g.
	// .hunkyard/live-cookies.txt) over committing live_cookie inline. live_cdp_url
	// reuses cookies from a local Chrome with remote debugging enabled.
	// Union ignore patterns
	merged.IgnorePatterns = append(merged.IgnorePatterns, project.IgnorePatterns...)
	// Union auto-viewed patterns (global + project both apply)
	merged.AutoViewedPatterns = append(merged.AutoViewedPatterns, project.AutoViewedPatterns...)
	merged.RiskPatterns = append(merged.RiskPatterns, project.RiskPatterns...)
	// Scalar override (not unioned): a non-empty project value wins via
	// preferProjectString. Empty keeps today's behavior (diff in git mode).
	merged.DefaultMarkdownView = preferProjectString(project.DefaultMarkdownView, merged.DefaultMarkdownView)
	mergeProjectPrompts(&merged, project)
	mergeProjectHooks(&merged, project)
	return merged
}

// mergePresenceBools copies project bool fields that use ConfigPresence so an
// explicit false can override a global true. Pointer *bool fields are copied
// by value (including nil) when present.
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

// validDefaultMarkdownView reports whether v is an allowed
// default_markdown_view value. Empty means unset (today's behavior).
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

// mergeProjectHooks unions project hook config onto merged (project overrides
// per key), mirroring mergeProjectPrompts.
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

// LoadConfig loads and merges configuration from all sources.
// projectDir is the repo root (or cwd if not in a git repo).
// Runtime defaults (ignore_patterns) are applied when no config file
// explicitly sets those fields.
func LoadConfig(projectDir string) Config { //nolint:gocyclo // Config precedence is kept explicit for auditability.
	// 1. Global config
	global, globalPresence, err := LoadConfigFile(GlobalConfigPath())
	if err != nil {
		warnf("reading global config: %v", err)
	}

	// 2. Project config (skip if same file as global config, e.g. when CWD is home dir)
	var project Config
	var projectPresence ConfigPresence
	projectConfigPath := filepath.Join(projectDir, ".hunkyard.config.json")
	globalAbs, _ := filepath.Abs(GlobalConfigPath())
	projectAbs, _ := filepath.Abs(projectConfigPath)
	if globalAbs != projectAbs {
		project, projectPresence, err = LoadConfigFile(projectConfigPath)
		if err != nil {
			warnf("reading project config: %v", err)
		}
		if projectPresence.Telemetry {
			warnf("telemetry in %s is ignored; set it in %s", projectConfigPath, GlobalConfigPath())
		}
	}

	// 3. Merge global + project
	merged := mergeConfigs(global, project, projectPresence)

	// 4. Apply runtime defaults for fields not explicitly set in any config file.
	if !globalPresence.IgnorePatterns && !projectPresence.IgnorePatterns {
		merged.IgnorePatterns = []string{".hunkyard/"}
	}
	if merged.Host == "" {
		merged.Host = "0.0.0.0"
	}

	// 5. Fall back to the git user name if no author configured.
	if merged.Author == "" {
		merged.Author = gitUserName()
	}

	return merged
}

// LoadPromptMaps reads prompts from global and project config without merging.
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

// LoadHookMaps reads hooks from global and project config without merging,
// mirroring LoadPromptMaps for command hooks.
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

// GlobalConfigPath returns the path to the global config file.
func GlobalConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".hunkyard.config.json")
}

// SaveGlobalConfig performs a read-modify-write on ~/.hunkyard.config.json.
// It uses map[string]json.RawMessage to preserve unknown keys.
// The apply function receives the raw map and should set or delete keys as needed.
// The file is written with 0600 permissions since it may contain user-specific settings.
//
// A sibling lockfile (`<path>.lock`) is held with flock for the duration of the
// read-modify-write so concurrent hunkyard invocations cannot
// lose updates. flock is released automatically when the process exits.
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

	raw := make(map[string]json.RawMessage)
	if data, err := os.ReadFile(path); err == nil {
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
	// atomicWriteFile (defined in daemon.go) writes via temp + fsync + rename.
	// A crash mid-write would otherwise truncate the global config.
	return AtomicWriteFile(path, data, 0o600)
}

// lockGlobalConfig acquires an exclusive flock on
// .hunkyard/locks/config.lock beside path, mirroring the
// pattern in acquireSessionLock. Returns an unlock func the caller must defer.
// Retries with exponential backoff up to a 5s deadline.
func lockGlobalConfig(path string) (func(), error) {
	lockPath := filepath.Join(filepath.Dir(path), ".hunkyard", "locks", "config.lock")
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

// gitUserName returns the git-configured user name, or empty string on error.
func gitUserName() string {
	out, err := exec.Command("git", "config", "user.name").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// config.MatchPattern checks if a file path matches an ignore pattern.
// Pattern types:
//   - "*.ext"         → matches files ending in .ext anywhere
//   - "dir/"          → matches all files under dir/
//   - "exact.file"    → matches filename anywhere in tree
//   - "path/*.ext"    → filepath.Match against full path
func MatchPattern(pattern, path string) bool {
	// Patterns are POSIX-style ("dir/", "path/*.ext"). On Windows incoming
	// paths may carry backslashes (raw output from filepath.WalkDir / Rel);
	// normalize so the matcher behaves identically across platforms.
	path = filepath.ToSlash(path)

	// Directory prefix match
	if strings.HasSuffix(pattern, "/") {
		prefix := pattern // includes trailing /
		return strings.HasPrefix(path, prefix) || strings.Contains(path, "/"+prefix)
	}

	// If pattern contains /, match against full path
	if strings.Contains(pattern, "/") {
		matched, _ := filepath.Match(pattern, path)
		return matched
	}

	// Match against filename only
	filename := filepath.Base(path)
	matched, _ := filepath.Match(pattern, filename)
	return matched
}

// filterIgnored removes FileChange entries matching any ignore pattern.
// FilterIgnored removes FileChange entries matching any ignore pattern.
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

// FilterPathsIgnored removes string paths matching any ignore pattern.
func FilterPathsIgnored(paths []string, patterns []string) []string {
	return filterPathsIgnored(paths, patterns)
}

// Used by handleFilesList to filter the file picker results.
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
