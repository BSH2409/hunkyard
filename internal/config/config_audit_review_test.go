package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func writeAuditReviewConfig(t *testing.T, dir, raw string) string {
	t.Helper()
	p := filepath.Join(dir, ".hunkyard.config.json")
	if err := os.WriteFile(p, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func auditBoolPtr(v bool) *bool { return &v }

type auditTriBool struct {
	key          string
	get          func(Config) *bool
	set          func(*Config, *bool)
	presence     func(ConfigPresence) bool
	enabled      func(Config) bool
	unsetDefault bool
}

func auditTriBoolKeys() []auditTriBool {
	return []auditTriBool{
		{
			key:          "cleanup_on_approve",
			get:          func(c Config) *bool { return c.CleanupOnApprove },
			set:          func(c *Config, v *bool) { c.CleanupOnApprove = v },
			presence:     func(p ConfigPresence) bool { return p.CleanupOnApprove },
			enabled:      func(c Config) bool { return c.CleanupOnApproveEnabled() },
			unsetDefault: true,
		},
		{
			key:          "notify_on_round_ready",
			get:          func(c Config) *bool { return c.NotifyOnRoundReady },
			set:          func(c *Config, v *bool) { c.NotifyOnRoundReady = v },
			presence:     func(p ConfigPresence) bool { return p.NotifyOnRoundReady },
			enabled:      func(c Config) bool { return c.NotifyOnRoundReadyEnabled() },
			unsetDefault: false,
		},
	}
}

func TestAuditReviewTriStateBoolLoad(t *testing.T) {
	for _, tb := range auditTriBoolKeys() {
		t.Run(tb.key+"/explicit true", func(t *testing.T) {
			dir := t.TempDir()
			cfg, presence, err := LoadConfigFile(writeAuditReviewConfig(t, dir, `{"`+tb.key+`": true}`))
			if err != nil {
				t.Fatalf("LoadConfigFile: %v", err)
			}
			if got := tb.get(cfg); got == nil || *got != true {
				t.Errorf("%s = %v, want pointer to true", tb.key, got)
			}
			if !tb.presence(presence) {
				t.Errorf("presence for %s = false, want true", tb.key)
			}
			if !tb.enabled(cfg) {
				t.Errorf("%sEnabled() = false, want true", tb.key)
			}
		})
		t.Run(tb.key+"/explicit false", func(t *testing.T) {
			dir := t.TempDir()
			cfg, presence, err := LoadConfigFile(writeAuditReviewConfig(t, dir, `{"`+tb.key+`": false}`))
			if err != nil {
				t.Fatalf("LoadConfigFile: %v", err)
			}
			if got := tb.get(cfg); got == nil || *got != false {
				t.Errorf("%s = %v, want pointer to false", tb.key, got)
			}
			if !tb.presence(presence) {
				t.Errorf("presence for %s = false, want true (explicit false must be tracked)", tb.key)
			}
			if tb.enabled(cfg) {
				t.Errorf("%sEnabled() = true, want false", tb.key)
			}
		})
		t.Run(tb.key+"/explicit null keeps presence", func(t *testing.T) {
			dir := t.TempDir()
			cfg, presence, err := LoadConfigFile(writeAuditReviewConfig(t, dir, `{"`+tb.key+`": null}`))
			if err != nil {
				t.Fatalf("LoadConfigFile: %v", err)
			}
			if got := tb.get(cfg); got != nil {
				t.Errorf("%s = %v, want nil pointer", tb.key, *got)
			}
			if !tb.presence(presence) {
				t.Errorf("presence for %s = false, want true (null is still present)", tb.key)
			}
			if got := tb.enabled(cfg); got != tb.unsetDefault {
				t.Errorf("%sEnabled() = %v, want unset default %v", tb.key, got, tb.unsetDefault)
			}
		})
		t.Run(tb.key+"/absent", func(t *testing.T) {
			dir := t.TempDir()
			cfg, presence, err := LoadConfigFile(writeAuditReviewConfig(t, dir, `{}`))
			if err != nil {
				t.Fatalf("LoadConfigFile: %v", err)
			}
			if got := tb.get(cfg); got != nil {
				t.Errorf("%s = %v, want nil pointer when absent", tb.key, *got)
			}
			if tb.presence(presence) {
				t.Errorf("presence for %s = true, want false when absent", tb.key)
			}
			if got := tb.enabled(cfg); got != tb.unsetDefault {
				t.Errorf("%sEnabled() = %v, want unset default %v", tb.key, got, tb.unsetDefault)
			}
		})
	}
}

func TestAuditReviewTriStateBoolPresenceMerge(t *testing.T) {
	for _, tb := range auditTriBoolKeys() {
		t.Run(tb.key+"/absent project keeps global true", func(t *testing.T) {
			global := Config{}
			tb.set(&global, auditBoolPtr(true))
			merged := mergeConfigs(global, Config{}, ConfigPresence{})
			if got := tb.get(merged); got == nil || *got != true {
				t.Errorf("merged %s = %v, want global pointer to true", tb.key, got)
			}
			if !tb.enabled(merged) {
				t.Errorf("%sEnabled() = false, want true", tb.key)
			}
		})
		t.Run(tb.key+"/absent project keeps global false", func(t *testing.T) {
			global := Config{}
			tb.set(&global, auditBoolPtr(false))
			merged := mergeConfigs(global, Config{}, ConfigPresence{})
			if got := tb.get(merged); got == nil || *got != false {
				t.Errorf("merged %s = %v, want global pointer to false", tb.key, got)
			}
			if tb.enabled(merged) {
				t.Errorf("%sEnabled() = true, want false", tb.key)
			}
		})
		t.Run(tb.key+"/project false overrides global true", func(t *testing.T) {
			global := Config{}
			tb.set(&global, auditBoolPtr(true))
			project := Config{}
			tb.set(&project, auditBoolPtr(false))
			presence := ConfigPresence{}
			setAuditTriBoolPresence(tb, &presence)
			merged := mergeConfigs(global, project, presence)
			if tb.enabled(merged) {
				t.Errorf("%sEnabled() = true, want false (explicit project false must win)", tb.key)
			}
		})
		t.Run(tb.key+"/project true overrides global false", func(t *testing.T) {
			global := Config{}
			tb.set(&global, auditBoolPtr(false))
			project := Config{}
			tb.set(&project, auditBoolPtr(true))
			presence := ConfigPresence{}
			setAuditTriBoolPresence(tb, &presence)
			merged := mergeConfigs(global, project, presence)
			if !tb.enabled(merged) {
				t.Errorf("%sEnabled() = false, want true (explicit project true must win)", tb.key)
			}
		})
		t.Run(tb.key+"/project true without presence bit is ignored", func(t *testing.T) {
			global := Config{}
			tb.set(&global, auditBoolPtr(false))
			project := Config{}
			tb.set(&project, auditBoolPtr(true))
			merged := mergeConfigs(global, project, ConfigPresence{})
			if got := tb.get(merged); got == nil || *got != false {
				t.Errorf("merged %s = %v, want global pointer to false (project without presence ignored)", tb.key, got)
			}
			if tb.enabled(merged) {
				t.Errorf("%sEnabled() = true, want false (global false kept)", tb.key)
			}
		})
		t.Run(tb.key+"/project null resets to unset default", func(t *testing.T) {
			global := Config{}
			tb.set(&global, auditBoolPtr(false))
			presence := ConfigPresence{}
			setAuditTriBoolPresence(tb, &presence)
			merged := mergeConfigs(global, Config{}, presence)
			if got := tb.get(merged); got != nil {
				t.Errorf("merged %s = %v, want nil pointer", tb.key, *got)
			}
			if got := tb.enabled(merged); got != tb.unsetDefault {
				t.Errorf("%sEnabled() = %v, want unset default %v", tb.key, got, tb.unsetDefault)
			}
		})
	}
}

func setAuditTriBoolPresence(tb auditTriBool, p *ConfigPresence) {
	switch tb.key {
	case "cleanup_on_approve":
		p.CleanupOnApprove = true
	case "notify_on_round_ready":
		p.NotifyOnRoundReady = true
	}
}

func TestAuditReviewCleanupOnApproveEndToEnd(t *testing.T) {
	homeDir := t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditReviewConfig(t, homeDir, `{"cleanup_on_approve": true}`)

	projectDir := t.TempDir()
	writeAuditReviewConfig(t, projectDir, `{"cleanup_on_approve": false}`)
	if got := LoadConfig(projectDir).CleanupOnApproveEnabled(); got {
		t.Error("CleanupOnApproveEnabled() = true, want false (project explicit false wins)")
	}

	emptyDir := t.TempDir()
	if got := LoadConfig(emptyDir).CleanupOnApproveEnabled(); !got {
		t.Error("CleanupOnApproveEnabled() = false, want true (global value)")
	}
}

func TestAuditReviewCleanupOnApproveGlobalFalseEndToEnd(t *testing.T) {
	homeDir := t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditReviewConfig(t, homeDir, `{"cleanup_on_approve": false}`)
	projectDir := t.TempDir()
	if got := LoadConfig(projectDir).CleanupOnApproveEnabled(); got {
		t.Error("CleanupOnApproveEnabled() = true, want false (global explicit false survives merge)")
	}
}

func TestAuditReviewNotifyOnRoundReadyEndToEnd(t *testing.T) {
	homeDir := t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditReviewConfig(t, homeDir, `{"notify_on_round_ready": true}`)

	projectDir := t.TempDir()
	if got := LoadConfig(projectDir).NotifyOnRoundReadyEnabled(); !got {
		t.Error("NotifyOnRoundReadyEnabled() = false, want true (global value)")
	}

	writeAuditReviewConfig(t, projectDir, `{"notify_on_round_ready": false}`)
	if got := LoadConfig(projectDir).NotifyOnRoundReadyEnabled(); got {
		t.Error("NotifyOnRoundReadyEnabled() = true, want false (project explicit false wins)")
	}
}

func TestAuditReviewDisableStatsLoad(t *testing.T) {
	dir := t.TempDir()
	cfg, presence, err := LoadConfigFile(writeAuditReviewConfig(t, dir, `{"disable_stats": true}`))
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if !cfg.DisableStats {
		t.Error("DisableStats = false, want true")
	}
	if !presence.DisableStats {
		t.Error("presence.DisableStats = false, want true")
	}
}

func TestAuditReviewDisableStatsGlobalEndToEnd(t *testing.T) {
	homeDir := t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditReviewConfig(t, homeDir, `{"disable_stats": true}`)
	projectDir := t.TempDir()
	if got := LoadConfig(projectDir).DisableStats; !got {
		t.Error("DisableStats = false, want true (global value reaches server stats gate)")
	}

	homeDir2 := t.TempDir()
	testutil.SetHome(t, homeDir2)
	if got := LoadConfig(t.TempDir()).DisableStats; got {
		t.Error("DisableStats = true, want false when unset")
	}
}

func TestAuditReviewDisableStatsProjectMerge(t *testing.T) {
	merged := mergeConfigs(Config{}, Config{DisableStats: true}, ConfigPresence{DisableStats: true})
	if !merged.DisableStats {
		t.Error("mergeConfigs dropped project disable_stats=true; want true")
	}

	merged = mergeConfigs(Config{DisableStats: true}, Config{DisableStats: false}, ConfigPresence{DisableStats: true})
	if merged.DisableStats {
		t.Error("mergeConfigs kept global disable_stats; want project explicit false")
	}

	merged = mergeConfigs(Config{DisableStats: true}, Config{}, ConfigPresence{})
	if !merged.DisableStats {
		t.Error("mergeConfigs cleared global disable_stats when project omitted key")
	}

	homeDir := t.TempDir()
	testutil.SetHome(t, homeDir)
	projectDir := t.TempDir()
	writeAuditReviewConfig(t, projectDir, `{"disable_stats": true}`)
	if got := LoadConfig(projectDir).DisableStats; !got {
		t.Error("LoadConfig ignored project-only disable_stats=true; want true")
	}

	writeAuditReviewConfig(t, homeDir, `{"disable_stats": false}`)
	writeAuditReviewConfig(t, projectDir, `{"disable_stats": true}`)
	if got := LoadConfig(projectDir).DisableStats; !got {
		t.Error("LoadConfig ignored project disable_stats over global false; want true")
	}
}

func TestAuditReviewAutoViewedPatternsEndToEnd(t *testing.T) {
	homeDir := t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditReviewConfig(t, homeDir, `{"auto_viewed_patterns": ["*.lock"]}`)
	projectDir := t.TempDir()
	writeAuditReviewConfig(t, projectDir, `{"auto_viewed_patterns": ["PLAN.md"]}`)

	got := LoadConfig(projectDir).AutoViewedPatterns
	want := []string{"*.lock", "PLAN.md"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("AutoViewedPatterns = %v, want union %v (global first)", got, want)
	}
}

func TestAuditReviewAutoViewedPatternsNoRuntimeDefault(t *testing.T) {
	homeDir := t.TempDir()
	testutil.SetHome(t, homeDir)
	projectDir := t.TempDir()
	cfg := LoadConfig(projectDir)
	if len(cfg.AutoViewedPatterns) != 0 {
		t.Errorf("AutoViewedPatterns = %v, want empty when unset", cfg.AutoViewedPatterns)
	}
	if !reflect.DeepEqual(cfg.IgnorePatterns, []string{".hunkyard/"}) {
		t.Errorf("IgnorePatterns = %v, want runtime default [.hunkyard/] in the same load (contrast)", cfg.IgnorePatterns)
	}
}

func TestAuditReviewAuthorMerge(t *testing.T) {
	tests := []struct {
		name    string
		global  string
		project string
		want    string
	}{
		{"project overrides global", "Global Author", "Project Author", "Project Author"},
		{"global kept when project empty", "Global Author", "", "Global Author"},
		{"project sets when global empty", "", "Project Author", "Project Author"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merged := mergeConfigs(Config{Author: tt.global}, Config{Author: tt.project}, ConfigPresence{})
			if merged.Author != tt.want {
				t.Errorf("merged.Author = %q, want %q", merged.Author, tt.want)
			}
		})
	}
}

func TestAuditReviewAuthorEndToEnd(t *testing.T) {
	homeDir := t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditReviewConfig(t, homeDir, `{"author": "Global Author"}`)
	projectDir := t.TempDir()
	writeAuditReviewConfig(t, projectDir, `{"author": "Project Author"}`)
	if got := LoadConfig(projectDir).Author; got != "Project Author" {
		t.Errorf("Author = %q, want Project Author (project wins end-to-end)", got)
	}

	emptyDir := t.TempDir()
	if got := LoadConfig(emptyDir).Author; got != "Global Author" {
		t.Errorf("Author = %q, want Global Author when project unset", got)
	}
}

func TestAuditReviewAuthorVCSFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake git/jj shims are POSIX shell scripts")
	}
	tests := []struct {
		name        string
		projectJSON string
		shims       map[string]string
		want        string
	}{
		{
			name:        "default uses git",
			projectJSON: `{}`,
			shims:       map[string]string{"git": "echo 'Git Shim User'"},
			want:        "Git Shim User",
		},
		{
			name:        "removed vcs value still uses git",
			projectJSON: `{"vcs": "jj"}`,
			shims:       map[string]string{"jj": "echo 'JJ Shim User'", "git": "echo 'Git Shim User'"},
			want:        "Git Shim User",
		},
		{
			name:        "git failure leaves author empty",
			projectJSON: `{}`,
			shims:       map[string]string{"git": "exit 1"},
			want:        "",
		},
		{
			name:        "explicit author skips fallback entirely",
			projectJSON: `{"author": "Configured Author"}`,
			shims:       map[string]string{"git": "echo 'Git Shim User'"},
			want:        "Configured Author",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			binDir := t.TempDir()
			for name, body := range tt.shims {
				shim := filepath.Join(binDir, name)
				if err := os.WriteFile(shim, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

			homeDir := t.TempDir()
			testutil.SetHome(t, homeDir)
			projectDir := t.TempDir()
			writeAuditReviewConfig(t, projectDir, tt.projectJSON)

			if got := LoadConfig(projectDir).Author; got != tt.want {
				t.Errorf("Author = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAuditReviewVCSMerge(t *testing.T) {
	tests := []struct {
		name    string
		global  string
		project string
		want    string
	}{
		{"global kept when project empty", "git", "", "git"},
		{"project sets when global empty", "", "git", "git"},
		{"both empty stays empty (auto-detect)", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			merged := mergeConfigs(Config{VCS: tt.global}, Config{VCS: tt.project}, ConfigPresence{})
			if merged.VCS != tt.want {
				t.Errorf("merged.VCS = %q, want %q", merged.VCS, tt.want)
			}
		})
	}
}

func TestAuditReviewVCSEndToEnd(t *testing.T) {
	homeDir := t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditReviewConfig(t, homeDir, `{"vcs": "git", "author": "A"}`)
	projectDir := t.TempDir()
	writeAuditReviewConfig(t, projectDir, `{"vcs": "jj", "author": "A"}`)
	if got := LoadConfig(projectDir).VCS; got != "git" {
		t.Errorf("VCS = %q, want git (removed project value is cleared at load)", got)
	}

	emptyDir := t.TempDir()
	if got := LoadConfig(emptyDir).VCS; got != "git" {
		t.Errorf("VCS = %q, want git when project unset", got)
	}
}

func TestAuditReviewDefaultMarkdownViewInvalidProjectKeepsGlobal(t *testing.T) {
	homeDir := t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditReviewConfig(t, homeDir, `{"default_markdown_view": "document", "author": "A"}`)
	projectDir := t.TempDir()
	writeAuditReviewConfig(t, projectDir, `{"default_markdown_view": "side-by-side"}`)

	if got := LoadConfig(projectDir).DefaultMarkdownView; got != "document" {
		t.Errorf("DefaultMarkdownView = %q, want global document (invalid project value cleared at load)", got)
	}

	homeDir2 := t.TempDir()
	testutil.SetHome(t, homeDir2)
	projectDir2 := t.TempDir()
	writeAuditReviewConfig(t, projectDir2, `{"default_markdown_view": "DOC"}`)
	if got := LoadConfig(projectDir2).DefaultMarkdownView; got != "" {
		t.Errorf("DefaultMarkdownView = %q, want empty (invalid value ignored)", got)
	}
}

func TestAuditReviewRiskPatternsEndToEnd(t *testing.T) {
	homeDir := t.TempDir()
	testutil.SetHome(t, homeDir)
	writeAuditReviewConfig(t, homeDir, `{"risk_patterns": ["**/crypto/**"]}`)
	projectDir := t.TempDir()
	writeAuditReviewConfig(t, projectDir, `{"risk_patterns": ["billing/**"]}`)
	got := LoadConfig(projectDir).RiskPatterns
	want := []string{"**/crypto/**", "billing/**"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RiskPatterns = %v, want union %v (global first)", got, want)
	}
	if cfg := LoadConfig(t.TempDir()); len(cfg.RiskPatterns) != 1 {
		t.Errorf("unset project kept only the global patterns: %v", cfg.RiskPatterns)
	}
}
