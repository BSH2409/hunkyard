package preferences

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"
)

type Config struct {
	Root  string
	Clock func() time.Time

	explicitRoot bool
	// agentsRoot is where versions before store format 4 kept the store and
	// persona copies: ~/.agents for the default root, else the root itself.
	agentsRoot string
}

// resolveConfig defaults the root to $HUNKYARD_PREFERENCES_HOME, then
// ~/.hunkyard. ~/.agents, the default before store format 4, stands for the
// default too, because installed hooks name it.
func resolveConfig(config Config) (Config, error) {
	if config.Root == "" {
		config.Root = strings.TrimSpace(os.Getenv("HUNKYARD_PREFERENCES_HOME"))
	} else if strings.TrimSpace(config.Root) == "" {
		return Config{}, fmt.Errorf("preference root cannot be empty")
	}
	home, err := homeDirectory()
	if err != nil && config.Root == "" {
		return Config{}, err
	}
	defaultRoot, agents := filepath.Join(home, ".hunkyard"), filepath.Join(home, ".agents")
	config.explicitRoot = config.Root != "" && (home == "" || filepath.Clean(config.Root) != defaultRoot && filepath.Clean(config.Root) != agents)
	if config.explicitRoot {
		config.Root, err = filepath.Abs(config.Root)
		if err != nil {
			return Config{}, err
		}
		if filepath.Dir(config.Root) == config.Root {
			return Config{}, fmt.Errorf("preference root cannot be the filesystem root")
		}
		config.agentsRoot = config.Root
	} else {
		config.Root, config.agentsRoot = defaultRoot, agents
	}
	if config.Clock == nil {
		config.Clock = func() time.Time { return time.Now().UTC() }
	}
	return config, nil
}

func homeDirectory() (string, error) {
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return home, nil
	}
	current, err := user.Current()
	if err != nil {
		return "", err
	}
	if current.HomeDir == "" {
		return "", fmt.Errorf("home directory is unavailable")
	}
	return current.HomeDir, nil
}
