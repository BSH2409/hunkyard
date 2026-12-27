package config

import (
	"os"
	"path/filepath"
	"strconv"

	"github.com/BSH2409/hunkyard/internal/vcs"
)

// Only a configured output is anchored to the config directory; explicit CLI
// outputs remain relative to the invoking CWD.
func LoadConfigForCommands(configDir string) Config {
	cfg := LoadConfig(configDir)
	if cfg.Output != "" && !filepath.IsAbs(cfg.Output) {
		cfg.Output = filepath.Join(configDir, cfg.Output)
	}
	return cfg
}

func LoadCurrentConfig() (Config, error) {
	configDir, err := os.Getwd()
	if err != nil {
		return Config{}, err
	}
	if v := vcs.DetectVCS(""); v != nil {
		if root, rootErr := v.RepoRoot(); rootErr == nil {
			configDir = root
		}
	}
	return LoadConfigForCommands(configDir), nil
}

func ResolvePort(flagPort, cfgPort int) int {
	if flagPort != 0 {
		return flagPort
	}
	if envPort := os.Getenv("HUNKYARD_PORT"); envPort != "" {
		if p, err := strconv.Atoi(envPort); err == nil {
			return p
		}
	}
	return cfgPort
}

func ResolveHost(flagHost, cfgHost string) string {
	if flagHost != "" {
		return flagHost
	}
	if envHost := os.Getenv("HUNKYARD_HOST"); envHost != "" {
		return envHost
	}
	return cfgHost
}
