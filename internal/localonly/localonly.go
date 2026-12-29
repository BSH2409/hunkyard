package localonly

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
)

var installed atomic.Bool

var userEnvironment []string

func Enabled() bool { return installed.Load() }

const ContentSecurityPolicy = "default-src 'self'; script-src 'self' 'unsafe-inline' 'wasm-unsafe-eval' blob:; worker-src 'self' blob:; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self' http://127.0.0.1:* http://localhost:* ws://127.0.0.1:* ws://localhost:*; frame-src 'self' http://127.0.0.1:* http://localhost:*; object-src 'none'; base-uri 'self'; form-action 'self'"

var PreviewContentSecurityPolicy = strings.Replace(ContentSecurityPolicy, "script-src 'self'", "script-src 'self' http://127.0.0.1:* http://localhost:*", 1)

// By default there is none, so the page loads its own fonts, scripts and images
// as it does when opened directly; Hunkyard itself still connects to nothing
// outside this machine.
func PagePolicy() string {
	if os.Getenv("HUNKYARD_BLOCK_EXTERNAL") == "1" {
		return PreviewContentSecurityPolicy
	}
	return ""
}

// The page frames the live proxy on the host it was opened by, which may be a
// LAN or container address when the review listens on every interface.
func ReviewPolicy(host string) string {
	if host == "" || host == "localhost" || host == "127.0.0.1" {
		return ContentSecurityPolicy
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return strings.Replace(ContentSecurityPolicy, "frame-src 'self'", "frame-src 'self' http://"+host+":*", 1)
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func CheckURL(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ws" && u.Scheme != "wss") || !loopback(u.Hostname()) {
		return fmt.Errorf("local-only build: external destination is unavailable")
	}
	return nil
}

func NewTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	dialer := &net.Dialer{}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || !loopback(host) {
			return nil, fmt.Errorf("local-only build: external connections are unavailable")
		}
		if host == "localhost" {
			host = "127.0.0.1"
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(host, port))
	}
	return transport
}

func Install() {
	userEnvironment = os.Environ()
	installed.Store(true)
	http.DefaultTransport = NewTransport()
	for key, value := range map[string]string{"GIT_NO_LAZY_FETCH": "1", "GIT_OPTIONAL_LOCKS": "0", "GIT_TERMINAL_PROMPT": "0"} {
		_ = os.Setenv(key, value)
	}
	appendGitConfig("core.fsmonitor", "false")
	appendGitConfig("diff.external", "")
	appendGitConfig("diff.submodule", "short")
	appendGitConfig("submodule.recurse", "false")
	// Git's clean/process filters can run commands even during a read-only diff.
	keys, _ := exec.Command("git", "config", "--null", "--name-only", "--get-regexp", `^filter\..*\.(clean|smudge|process|required)$`).Output()
	for _, key := range strings.Split(string(keys), "\x00") {
		if key == "" {
			continue
		}
		value := ""
		if strings.HasSuffix(key, ".required") {
			value = "false"
		}
		appendGitConfig(key, value)
	}
}

// UserEnvironment is the environment without Install's Git settings, for commands
// of the user's own.
func UserEnvironment() []string {
	if !installed.Load() {
		return os.Environ()
	}
	return userEnvironment
}

func appendGitConfig(key, value string) {
	count, err := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT"))
	if err != nil || count < 0 {
		count = 0
	}
	_ = os.Setenv("GIT_CONFIG_KEY_"+strconv.Itoa(count), key)
	_ = os.Setenv("GIT_CONFIG_VALUE_"+strconv.Itoa(count), value)
	_ = os.Setenv("GIT_CONFIG_COUNT", strconv.Itoa(count+1))
}

//nolint:gocyclo // The command allowlist and listener guards are explicit at the CLI boundary.
func ValidateArgs(args []string) error {
	if len(args) == 0 {
		return nil
	}
	switch args[0] {
	case "preferences", "tools", "_tools-hook":
		return nil // Their --host names an agent, not a listener address.
	}
	if args[0] == "install" && len(args) > 1 {
		for _, arg := range args[1:] {
			if strings.HasPrefix(arg, "-") {
				continue
			}
			switch arg {
			case "codex", "codex-plugin", "claude", "claude-code", "claude-statusline", "claude-tools", "all", "prompts":
			default:
				return fmt.Errorf("local-only build: install supports Codex and Claude file-based integrations")
			}
		}
	}
	switch args[0] {
	case "pr", "pull", "push":
		return fmt.Errorf("local-only build: %s is unavailable; use a local --range comparison", args[0])
	}
	for i, arg := range args {
		flag, value, hasValue := strings.Cut(arg, "=")
		switch flag {
		case "--pr", "--remote", "--public-url":
			return fmt.Errorf("local-only build: %s is unavailable", flag)
		case "--vcs":
			if !hasValue && i+1 < len(args) {
				value = args[i+1]
			}
			if value != "git" {
				return fmt.Errorf("local-only build supports only the Git backend; use --vcs git")
			}
		case "--host":
			if !hasValue && i+1 < len(args) {
				value = args[i+1]
			}
			if !loopback(value) && value != "0.0.0.0" && value != "::" {
				return fmt.Errorf("local-only build: listener must use a loopback or wildcard address")
			}
		}
	}
	for i, arg := range args {
		if i == 0 || (i == 1 && args[0] == "live") {
			if strings.HasPrefix(arg, "http://") || strings.HasPrefix(arg, "https://") {
				if err := CheckURL(arg); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
