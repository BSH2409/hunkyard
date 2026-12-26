package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// SettingKind is how a setting is edited and written to the file.
type SettingKind string

const (
	SettingSwitch SettingKind = "switch" // on or off
	SettingChoice SettingKind = "choice" // one of Choices, or any text with AllowsOther
	SettingNumber SettingKind = "number"
	SettingText   SettingKind = "text"
	SettingList   SettingKind = "list" // comma-separated
)

// SettingGroup is the page of the settings menu a setting is on.
type SettingGroup string

const (
	ReviewSettings     SettingGroup = "Reviews"
	PreferenceSettings SettingGroup = "Preferences"
	PrivacySettings    SettingGroup = "Privacy"
)

// SettingSource is where a setting's value comes from.
type SettingSource string

const (
	FromDefault     SettingSource = "default"
	FromGlobal      SettingSource = "global"
	FromProject     SettingSource = "project"
	FromEnvironment SettingSource = "environment"
)

const (
	switchOn  = "on"
	switchOff = "off"
)

// SettingOption is a value a choice offers and the words that explain it.
type SettingOption struct{ Value, Label string }

// Setting describes one key of the global config as a person sees it. Values
// are text: "on" and "off" for a switch, commas between a list's items.
type Setting struct {
	Key         string // the path in the file, "preferences_adviser.model"
	Label, Help string
	Group       SettingGroup
	IsAdvanced  bool
	Kind        SettingKind
	Unit        string
	WhenEmpty   string // what no value means, in words
	WhenZero    string // what 0 means, in words
	AllowsOther bool
	// IsNegated is a switch whose key says the opposite of its label, such
	// as no_open under "Open the browser".
	IsNegated bool
	// IsRestart is a setting a running review keeps until it starts again.
	IsRestart bool

	fallback    string
	fallbackOf  func(valueOf func(key string) string) string // a default that depends on other settings
	options     []SettingOption
	optionsOf   func(valueOf func(key string) string) []SettingOption
	check       func(text string) error
	inProject   bool // a project's file can set it
	addsProject bool // a project's list is added to the global one
	environment string
	fromEnv     func(value string) (text string, ok bool)
	// modelKeys name models of the CLI this setting chooses, so a change of
	// CLI removes the ones it does not have.
	modelKeys []string
}

// SettingValue is a setting with what it is set to.
type SettingValue struct {
	Setting
	Value       string // in effect
	Default     string
	Source      SettingSource
	IsSet       bool   // the global file has the key
	Global      string // the global file's value, when it has a usable one
	Added       string // what this project's file adds to a list
	Environment string // the variable that sets it, when one does
	Problem     string // why the global file's value is not used
	Options     []SettingOption
}

// IsOverridden reports whether changing the global value has no effect here.
func (v SettingValue) IsOverridden() bool {
	return v.Source == FromProject || v.Source == FromEnvironment
}

// FileOnlySetting is a key that is edited in the config file.
type FileOnlySetting struct{ Key, Help string }

// FileOnlySettings are the keys without a place in the settings menu.
var FileOnlySettings = []FileOnlySetting{
	{"prompts", "Templates for the message the agent gets when a review ends."},
	{"hooks", "Commands to run when a review ends."},
	{"live_cookie", "Session cookies for live mode. Prefer live_cookie_file, which keeps them out of the config."},
	{"preferences_pack_shadow", "Experiment: which other ways to send pack rules are compared with the one in use."},
	{"vcs", "The version control system. Git is the only one."},
}

var effortOptions = []SettingOption{{"low", ""}, {"medium", ""}, {"high", ""}}

var settings = []Setting{
	{Key: "no_open", Label: "Open the browser", Group: ReviewSettings, Kind: SettingSwitch, IsNegated: true, fallback: switchOn, inProject: true,
		Help: "Open the review page when a review starts. When it is off, the address is printed."},
	{Key: "host", Label: "Listen on", Group: ReviewSettings, Kind: SettingChoice, AllowsOther: true, IsRestart: true, fallback: "0.0.0.0",
		options:     []SettingOption{{"127.0.0.1", "this computer only"}, {"0.0.0.0", "every network, needed inside Docker"}},
		check:       checkHost,
		environment: "HUNKYARD_HOST", fromEnv: anyText,
		Help: "The review page has no login. On any address other than this computer, whoever can reach the port can read your code and write comments."},
	{Key: "port", Label: "Port", Group: ReviewSettings, Kind: SettingNumber, IsRestart: true, fallback: "5000", inProject: true,
		check:       checkWithin(1, 65535),
		environment: "HUNKYARD_PORT", fromEnv: wholeNumber,
		Help: "Unless you set one, a review takes a free port when 5000 is busy. Live and preview reviews also use the next port."},
	{Key: "notify_on_round_ready", Label: "Notify me when a round is ready", Group: ReviewSettings, Kind: SettingSwitch, fallback: switchOff, inProject: true,
		Help: "Show a desktop notification when the agent has finished a round and it is your turn."},
	{Key: "cleanup_on_approve", Label: "Clean up after approval", Group: ReviewSettings, Kind: SettingSwitch, fallback: switchOn, inProject: true,
		Help: "Delete a review's file once you approve it with no open comments."},
	{Key: "stale_review_days", Label: "Keep reviews for", Group: ReviewSettings, Kind: SettingNumber, Unit: "days", fallback: strconv.Itoa(DefaultStaleReviewDays),
		check: checkWithin(1, 36500),
		Help:  "Delete reviews nobody touched for this long."},
	{Key: "idle_pause_minutes", Label: "Pause when idle for", Group: ReviewSettings, WhenZero: "never", Kind: SettingNumber, Unit: "minutes", IsRestart: true, fallback: strconv.Itoa(DefaultIdlePauseMinutes),
		check:       checkWithin(0, 525600),
		environment: "HUNKYARD_IDLE_PAUSE_MINUTES", fromEnv: wholeNumber,
		Help: "Pause a review nobody uses and free its port. You can resume it later. 0 never pauses."},
	{Key: "default_markdown_view", Label: "Markdown opens as", Group: ReviewSettings, Kind: SettingChoice, fallback: "diff", inProject: true,
		options: []SettingOption{{"diff", "the changed lines"}, {"document", "the rendered page"}},
		Help:    "How a changed Markdown file is shown first in a Git review."},
	{Key: "author", Label: "Author", Group: ReviewSettings, WhenEmpty: "none", Kind: SettingText, inProject: true, fallbackOf: func(func(string) string) string { return gitUserName() },
		Help: "The name on your comments. By default, your Git user name."},
	{Key: "review_suggestions", Label: "Suggest a review after a push", Group: ReviewSettings, Kind: SettingChoice, fallback: switchOff,
		options: []SettingOption{{switchOff, ""}, {"show", "say how much of the branch you have not opened"}, {"record", "only count it in the usage log"}},
		Help:    "After the agent pushes, say how many changed lines of the branch you have not opened in Hunkyard. Needs the preference hooks."},

	{Key: "base_branch", Label: "Base branch", Group: ReviewSettings, IsAdvanced: true, WhenEmpty: "the repository's default", Kind: SettingText, inProject: true, check: checkOneWord,
		Help: "The branch changes are compared with. By default, the repository's default branch."},
	{Key: "close_on_approve_after_ms", Label: "Close the tab after approval", Group: ReviewSettings, IsAdvanced: true, WhenEmpty: "never", Kind: SettingNumber, Unit: "ms",
		check: checkWithin(0, 3600000),
		Help:  "Close the review tab this long after you approve with no open comments. By default it stays open."},
	{Key: "ignore_patterns", Label: "Ignored files", Group: ReviewSettings, IsAdvanced: true, WhenEmpty: "none", Kind: SettingList, fallback: ".hunkyard/", inProject: true, addsProject: true,
		Help: "Leave these out of reviews: *.ext, dir/, a file name, or path/*.ext, separated by commas."},
	{Key: "auto_viewed_patterns", Label: "Files marked as viewed", Group: ReviewSettings, IsAdvanced: true, WhenEmpty: "none", Kind: SettingList, inProject: true, addsProject: true,
		Help: "Start these files collapsed and marked as viewed, separated by commas."},
	{Key: "risk_patterns", Label: "Sensitive files", Group: ReviewSettings, IsAdvanced: true, WhenEmpty: "the built-in ones", Kind: SettingList, inProject: true, addsProject: true,
		Help: "Paths the By risk order puts first, besides the built-in ones such as **/auth/**, separated by commas."},
	{Key: "open_cmd", Label: "Browser command", Group: ReviewSettings, IsAdvanced: true, WhenEmpty: "the system's browser", Kind: SettingText,
		Help: "The command that opens a review's address. By default, the system's browser."},
	{Key: "public_url", Label: "Public address", Group: ReviewSettings, IsAdvanced: true, WhenEmpty: "none", Kind: SettingText, IsRestart: true,
		check:       func(text string) error { _, err := NormalizePublicURL(text); return err },
		environment: "HUNKYARD_PUBLIC_URL", fromEnv: func(value string) (string, bool) { return value, true },
		Help: "The address to print and open when a proxy such as tailscale serve is in front of Hunkyard."},
	{Key: "output", Label: "Data folder", Group: ReviewSettings, IsAdvanced: true, Kind: SettingText, inProject: true, fallback: "~/.hunkyard", check: checkAbsolutePath,
		Help: "The folder that holds the reviews. Reviews in the old folder stay there."},
	{Key: "quiet", Label: "Quiet", Group: ReviewSettings, IsAdvanced: true, Kind: SettingSwitch, fallback: switchOff, inProject: true,
		Help: "Leave out status lines, tips and the summary in the terminal when all goes well."},
	{Key: "plan_approve_mode", Label: "Claude Code mode after a plan", Group: ReviewSettings, IsAdvanced: true, WhenEmpty: "unchanged", Kind: SettingChoice,
		options: []SettingOption{{"default", ""}, {"manual", ""}, {"acceptEdits", ""}, {"plan", ""}, {"auto", ""}, {"dontAsk", ""}, {"bypassPermissions", "no permission checks"}},
		Help:    "The permission mode Claude Code switches to when you approve a plan. By default it stays as it is."},
	{Key: "agent_cmd", Label: "Agent command", Group: ReviewSettings, IsAdvanced: true, WhenEmpty: "none", Kind: SettingText,
		Help: "The command that gets a comment you send to the agent from the review page."},
	{Key: "live_cookie_file", Label: "Live mode cookie file", Group: ReviewSettings, IsAdvanced: true, WhenEmpty: "none", Kind: SettingText, inProject: true,
		Help: "A file with the session cookies live mode sends to your app."},
	{Key: "live_cdp_url", Label: "Live mode Chrome address", Group: ReviewSettings, IsAdvanced: true, WhenEmpty: "none", Kind: SettingText, inProject: true, check: checkDevToolsURL,
		Help: "A Chrome started with remote debugging, such as http://127.0.0.1:9222, whose cookies live mode reuses."},

	{Key: "preferences_maintenance.host", Label: "Maintenance runs on", Group: PreferenceSettings, Kind: SettingChoice, fallback: switchOff,
		options:   []SettingOption{{switchOff, ""}, {"claude", "Claude Code"}, {"codex", "Codex"}},
		modelKeys: []string{"preferences_maintenance.model"},
		Help:      "The AI that turns your corrections into rules, once a day. It uses that AI's account."},
	{Key: "preferences_maintenance.model", Label: "Maintenance model", Group: PreferenceSettings, WhenEmpty: "no AI chosen", Kind: SettingChoice, AllowsOther: true, check: checkModel,
		optionsOf: func(valueOf func(string) string) []SettingOption {
			return modelOptions(valueOf("preferences_maintenance.host"))
		},
		fallbackOf: func(valueOf func(string) string) string {
			return preferencesMaintenanceDefaults[valueOf("preferences_maintenance.host")].Model
		},
		Help: "The model maintenance runs."},
	{Key: "preferences_maintenance.effort", Label: "Maintenance effort", Group: PreferenceSettings, WhenEmpty: "no AI chosen", Kind: SettingChoice, options: effortOptions,
		fallbackOf: func(valueOf func(string) string) string {
			return preferencesMaintenanceDefaults[valueOf("preferences_maintenance.host")].Effort
		},
		Help: "How long the maintenance model thinks."},
	{Key: "preferences_maintenance.polish.auto", Label: "Polish rules automatically", Group: PreferenceSettings, Kind: SettingSwitch, fallback: switchOff,
		Help: "After maintenance, reword and merge rules that overlap. Needs maintenance."},
	{Key: "preferences_maintenance.polish.interval", Label: "Polish every", Group: PreferenceSettings, Kind: SettingText, fallback: "1d", check: checkInterval,
		Help: "Whole hours or days, such as 12h, 1d or 7d."},
	{Key: "preferences_adviser.host", Label: "The Yard's AI", Group: PreferenceSettings, WhenEmpty: "none installed", Kind: SettingChoice, fallbackOf: func(func(string) string) string { return installedAdviser() },
		options:   []SettingOption{{"claude", "Claude Code"}, {"codex", "Codex"}},
		modelKeys: []string{"preferences_adviser.model", "preferences_adviser.polish.model"},
		Help:      "The AI that auto resolve and Polish run on. By default, the first one installed."},
	{Key: "preferences_adviser.model", Label: "Auto resolve model", Group: PreferenceSettings, WhenEmpty: "no AI chosen", Kind: SettingChoice, AllowsOther: true, check: checkModel,
		optionsOf: adviserOptions, fallbackOf: adviserFallback(AdviserResolve, false),
		Help: "The model that decides suggestions in the Yard."},
	{Key: "preferences_adviser.effort", Label: "Auto resolve effort", Group: PreferenceSettings, WhenEmpty: "no AI chosen", Kind: SettingChoice, options: effortOptions, fallbackOf: adviserFallback(AdviserResolve, true),
		Help: "How long the auto resolve model thinks."},
	{Key: "preferences_adviser.polish.model", Label: "Polish model", Group: PreferenceSettings, WhenEmpty: "no AI chosen", Kind: SettingChoice, AllowsOther: true, check: checkModel,
		optionsOf: adviserOptions, fallbackOf: adviserFallback(AdviserPolish, false),
		Help: "The model that polishes rules, from the Yard or automatically."},
	{Key: "preferences_adviser.polish.effort", Label: "Polish effort", Group: PreferenceSettings, WhenEmpty: "no AI chosen", Kind: SettingChoice, options: effortOptions, fallbackOf: adviserFallback(AdviserPolish, true),
		Help: "How long the Polish model thinks."},
	{Key: "restate_prompt_words", Label: "Restate prompts from", Group: PreferenceSettings, WhenZero: "off", Kind: SettingNumber, Unit: "words", fallback: "0", check: checkWithin(0, 600),
		Help: "Ask the agent to open its answer to a prompt this long with the requests it understood. 0 never asks."},

	{Key: "preferences_standing_rules", Label: "Standing rules", Group: PreferenceSettings, WhenZero: "none", Kind: SettingNumber, Unit: "rules", fallback: "0", check: checkWithin(0, 200),
		Help: "Send this many of the rules that mattered most often at the start of every session. Each takes room in the agent's context."},

	{Key: "preferences_delivery", Label: "Send rules", Group: PreferenceSettings, IsAdvanced: true, Kind: SettingChoice, fallback: "ranked",
		options:     []SettingOption{{"ranked", "once, and again after a compaction"}, {"classic", "every rule with every prompt"}},
		environment: "HUNKYARD_PREFERENCES_DELIVERY", fromEnv: oneOf(PreferencesDeliveryModes),
		Help: "How your rules reach the agent."},
	{Key: "preferences_pack_delivery", Label: "Send pack rules", Group: PreferenceSettings, IsAdvanced: true, Kind: SettingChoice, fallback: "pull",
		options:     []SettingOption{{"pull", "the agent reads a pack when it needs it"}, {"push", "matched to each prompt"}, {"intent", "also a few for the kind of request"}, {"intent-model", "also a few, the request sorted by your trained model"}, {"intent-personal", "as intent-model, with personal rules it scores"}, {"rerank", "also the rules that model ranks highest"}},
		environment: "HUNKYARD_PACK_PROMPT_DELIVERY", fromEnv: oneOf(PreferencesPackDeliveryModes),
		Help: "How rules from installed packs reach the agent."},

	{Key: "telemetry", Label: "Usage log", Group: PrivacySettings, Kind: SettingSwitch, fallback: switchOff,
		environment: "HUNKYARD_TELEMETRY",
		fromEnv: func(value string) (string, bool) {
			text, ok := map[string]string{"1": switchOn, "0": switchOff}[value]
			return text, ok
		},
		Help: "Keep a log of how you use Hunkyard on this computer. It holds counts and times, never prompts, code or paths, and is never sent anywhere."},
	{Key: "disable_stats", Label: "Review statistics", Group: PrivacySettings, Kind: SettingSwitch, IsNegated: true, fallback: switchOn, inProject: true,
		Help: "Count your reviews and comments for hunkyard stats, on this computer."},
	{Key: "no_update_check", Label: "Check for updates", Group: PrivacySettings, Kind: SettingSwitch, IsNegated: true, fallback: switchOn,
		environment: "HUNKYARD_NO_UPDATE_CHECK", fromEnv: func(value string) (string, bool) { return switchOff, value == "1" },
		Help: "Ask GitHub once a day whether there is a newer release."},
	{Key: "no_integration_check", Label: "Check the agent skills", Group: PrivacySettings, Kind: SettingSwitch, IsNegated: true, fallback: switchOn, inProject: true,
		environment: "HUNKYARD_NO_INTEGRATION_CHECK", fromEnv: func(value string) (string, bool) { return switchOff, value != "" },
		Help: "Say when a review starts that an installed skill is out of date or missing."},
	{Key: "telemetry_model_requests", Label: "Log Codex model requests", Group: PrivacySettings, IsAdvanced: true, Kind: SettingSwitch, fallback: switchOff,
		Help: "Add the outcome and token counts of Codex requests to the usage log. Needs the usage log, and Codex's hooks installed again."},
}

func anyText(value string) (string, bool) { return value, value != "" }

func wholeNumber(value string) (string, bool) {
	n, err := strconv.Atoi(value)
	return strconv.Itoa(max(n, 0)), err == nil
}

func oneOf(values []string) func(string) (string, bool) {
	return func(value string) (string, bool) { return value, slices.Contains(values, value) }
}

func modelOptions(host string) []SettingOption {
	options := []SettingOption{}
	for _, model := range AdviserModels[host] {
		options = append(options, SettingOption{Value: model})
	}
	return options
}

func adviserOptions(valueOf func(string) string) []SettingOption {
	return modelOptions(valueOf("preferences_adviser.host"))
}

func adviserFallback(job AdviserJob, isEffort bool) func(func(string) string) string {
	return func(valueOf func(string) string) string {
		defaults := AdviserDefault(job, valueOf("preferences_adviser.host"))
		if isEffort {
			return defaults.Effort
		}
		return defaults.Model
	}
}

func checkWithin(low, high int) func(string) error {
	return func(text string) error {
		if n, err := strconv.Atoi(text); err != nil || n < low || n > high {
			return fmt.Errorf("type a whole number from %d to %d", low, high)
		}
		return nil
	}
}

func checkHost(text string) error {
	if net.ParseIP(text) == nil && (strings.ContainsAny(text, " \t:/") || strings.Trim(text, "0123456789.") == "") {
		return errors.New("type an IP address or a host name, without a port")
	}
	return nil
}

func checkOneWord(text string) error {
	if strings.ContainsAny(text, " \t") {
		return errors.New("a branch name has no spaces")
	}
	return nil
}

func checkAbsolutePath(text string) error {
	if !filepath.IsAbs(text) {
		return errors.New("type the full path, starting at the root")
	}
	return nil
}

func checkDevToolsURL(text string) error {
	if u, err := url.Parse(text); err != nil || !slices.Contains([]string{"http", "https", "ws", "wss"}, u.Scheme) || u.Host == "" {
		return errors.New("type an address such as http://127.0.0.1:9222")
	}
	return nil
}

func checkModel(text string) error {
	if !ValidAdviserModel(text) {
		return errors.New("a model id has only letters, digits, '.', '-', '_' and ':'")
	}
	return nil
}

func checkInterval(text string) error {
	if _, ok := ParseAutoPolishInterval(text); !ok {
		return errors.New("type whole hours or days, such as 12h or 7d")
	}
	return nil
}

// checked is text as the setting keeps it, or why it is refused.
func (s Setting) checked(text string) (string, error) {
	text = strings.TrimSpace(text)
	switch s.Kind {
	case SettingSwitch:
		if text != switchOn && text != switchOff {
			return "", errors.New("choose on or off")
		}
	case SettingChoice:
		if s.AllowsOther {
			break
		}
		values := []string{}
		for _, option := range s.options {
			values = append(values, option.Value)
		}
		if !slices.Contains(values, text) {
			return "", fmt.Errorf("choose one of %s", strings.Join(values, ", "))
		}
	case SettingList:
		return strings.Join(splitList(text), ", "), nil
	}
	if s.check != nil {
		return text, s.check(text)
	}
	return text, nil
}

func splitList(text string) []string {
	items := []string{}
	for item := range strings.SplitSeq(text, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// encoded is checked text as the file holds it.
func (s Setting) encoded(text string) any {
	switch s.Kind {
	case SettingSwitch:
		return (text == switchOn) != s.IsNegated
	case SettingNumber:
		n, _ := strconv.Atoi(text)
		return n
	case SettingList:
		return splitList(text)
	}
	return text
}

// decoded is the text of a value from a file.
func (s Setting) decoded(raw json.RawMessage) (string, error) {
	var text string
	var err error
	switch s.Kind {
	case SettingSwitch:
		var on bool
		err = json.Unmarshal(raw, &on)
		text = switchOff
		if on != s.IsNegated {
			text = switchOn
		}
	case SettingNumber:
		var n int
		err = json.Unmarshal(raw, &n)
		text = strconv.Itoa(n)
	case SettingList:
		var items []string
		err = json.Unmarshal(raw, &items)
		text = strings.Join(items, ", ")
	default:
		err = json.Unmarshal(raw, &text)
	}
	if err != nil {
		return "", fmt.Errorf("%s in the file is not a %s", raw, map[SettingKind]string{SettingSwitch: "true or false", SettingNumber: "whole number", SettingList: "list of texts"}[s.Kind])
	}
	return s.checked(text)
}

// FindSetting is the setting with key.
func FindSetting(key string) (Setting, bool) {
	i := slices.IndexFunc(settings, func(s Setting) bool { return s.Key == key })
	if i < 0 {
		return Setting{}, false
	}
	return settings[i], true
}

type configObject = map[string]json.RawMessage

func readConfigObject(path string) (configObject, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return configObject{}, nil
	}
	if err != nil {
		return nil, err
	}
	object := configObject{}
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	return object, nil
}

// lookup finds a dotted key.
func lookup(object configObject, key string) (json.RawMessage, bool) {
	name, rest, isNested := strings.Cut(key, ".")
	raw, ok := object[name]
	if !ok || string(raw) == "null" {
		return nil, false
	}
	if !isNested {
		return raw, true
	}
	inner := configObject{}
	if json.Unmarshal(raw, &inner) != nil {
		return nil, false
	}
	return lookup(inner, rest)
}

// ReadSettings is every setting with its value for a project: the
// environment wins over the project's file, that over the global one, and
// that over the default. A file that cannot be parsed is an error; one bad
// value is that setting's Problem.
func ReadSettings(projectDir string) ([]SettingValue, error) {
	global, err := readConfigObject(GlobalConfigPath())
	if err != nil {
		return nil, err
	}
	project := configObject{}
	if projectPath := filepath.Join(projectDir, ".hunkyard.config.json"); projectPath != GlobalConfigPath() {
		// A broken project file is the project's to fix; reviews ignore it.
		project, _ = readConfigObject(projectPath)
	}
	known := map[string]string{}
	valueOf := func(key string) string { return known[key] }
	values := make([]SettingValue, 0, len(settings))
	for _, setting := range settings {
		value := setting.read(global, project, valueOf)
		known[setting.Key] = value.Value
		values = append(values, value)
	}
	return values, nil
}

func (s Setting) read(global, project configObject, valueOf func(string) string) SettingValue {
	value := SettingValue{Setting: s, Default: s.fallback, Options: s.options}
	if s.fallbackOf != nil {
		value.Default = s.fallbackOf(valueOf)
	}
	if s.optionsOf != nil {
		value.Options = s.optionsOf(valueOf)
	}
	value.Value, value.Source = value.Default, FromDefault
	if raw, ok := lookup(global, s.Key); ok {
		value.IsSet = true
		if text, err := s.decoded(raw); err != nil {
			value.Problem = err.Error()
		} else {
			value.Global, value.Value, value.Source = text, text, FromGlobal
		}
	}
	if raw, ok := lookup(project, s.Key); ok && s.inProject {
		if text, err := s.decoded(raw); err == nil {
			if s.addsProject {
				value.Added = text
			} else {
				value.Value, value.Source = text, FromProject
			}
		}
	}
	if raw, ok := os.LookupEnv(s.environment); ok {
		if text, ok := s.fromEnv(raw); ok {
			value.Value, value.Source, value.Environment = text, FromEnvironment, s.environment
		}
	}
	return value
}

// SaveSetting writes one setting to the global config, keeping every other
// key. Empty text resets it, and so does a choice's "off", which the file
// says by not having the key.
func SaveSetting(key, text string) error {
	setting, ok := FindSetting(key)
	if !ok {
		return fmt.Errorf("unknown setting %q", key)
	}
	if strings.TrimSpace(text) == "" {
		return ResetSetting(key)
	}
	text, err := setting.checked(text)
	if err != nil {
		return err
	}
	if setting.Kind == SettingChoice && text == switchOff {
		return ResetSetting(key)
	}
	raw, err := json.Marshal(setting.encoded(text))
	if err != nil {
		return err
	}
	return SaveGlobalConfig(func(object map[string]json.RawMessage) error {
		if err := setting.dropForeignModels(object, text); err != nil {
			return err
		}
		return replaceKey(object, key, raw)
	})
}

// ResetSetting removes one setting from the global config, so its default
// applies.
func ResetSetting(key string) error {
	setting, ok := FindSetting(key)
	if !ok {
		return fmt.Errorf("unknown setting %q", key)
	}
	return SaveGlobalConfig(func(object map[string]json.RawMessage) error {
		if err := setting.dropForeignModels(object, setting.fallback); err != nil {
			return err
		}
		return replaceKey(object, key, nil)
	})
}

// dropForeignModels removes the models of another CLI when host becomes the
// one these jobs run on.
func (s Setting) dropForeignModels(object configObject, host string) error {
	for _, key := range s.modelKeys {
		var model string
		raw, ok := lookup(object, key)
		if !ok || json.Unmarshal(raw, &model) == nil && slices.Contains(AdviserModels[cmp.Or(host, installedAdviser())], model) {
			continue
		}
		if current, _ := lookup(object, s.Key); string(current) == strconv.Quote(host) {
			continue
		}
		if err := replaceKey(object, key, nil); err != nil {
			return err
		}
	}
	return nil
}

// replaceKey sets a dotted key, or removes it when raw is nil together with
// the objects that leaves empty.
func replaceKey(object configObject, key string, raw json.RawMessage) error {
	name, rest, isNested := strings.Cut(key, ".")
	if !isNested {
		if raw == nil {
			delete(object, name)
		} else {
			object[name] = raw
		}
		return nil
	}
	inner := configObject{}
	if current, ok := object[name]; ok {
		if err := json.Unmarshal(current, &inner); err != nil {
			return fmt.Errorf("%s in the config file is not an object; correct it there first", name)
		}
	}
	if inner == nil {
		inner = configObject{}
	}
	if err := replaceKey(inner, rest, raw); err != nil {
		return err
	}
	if len(inner) == 0 {
		delete(object, name)
		return nil
	}
	encoded, err := json.Marshal(inner)
	if err != nil {
		return err
	}
	object[name] = encoded
	return nil
}
