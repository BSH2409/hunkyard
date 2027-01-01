package secretguard

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
)

const sniffedBytes = 64 << 10

var (
	privateKeyHeader = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY`)
	sampleSuffixes   = []string{"example", "sample", "template", "dist", "defaults"}
	sshKeyName       = regexp.MustCompile(`^id_(?:rsa|dsa|ecdsa|ed25519)(?:_sk)?$`)
	keyStores        = []string{".p12", ".pfx", ".ppk", ".jks", ".keystore"}
	keyFiles         = []string{".pem", ".key"}
)

// credentialFiles are matched by the end of the path. Those that projects also
// keep without a secret hold one only when credential matches.
var credentialFiles = []struct {
	path       string
	credential *regexp.Regexp
}{
	{path: ".aws/credentials"},
	{path: ".azure/accesstokens.json"},
	{path: ".azure/msal_token_cache.json"},
	{path: ".config/gcloud/application_default_credentials.json"},
	{path: ".config/gcloud/credentials.db"},
	{path: ".config/gcloud/access_tokens.db"},
	{path: ".kube/config"},
	{path: ".terraform.d/credentials.tfrc.json"},
	{path: ".docker/config.json", credential: regexp.MustCompile(`"(?:auth|identitytoken)"\s*:`)},
	{path: ".claude/.credentials.json"},
	{path: ".codex/auth.json"},
	{path: ".git-credentials"},
	{path: ".config/git/credentials"},
	{path: ".config/gh/hosts.yml"},
	{path: ".netrc"},
	{path: "_netrc"},
	{path: ".pypirc"},
	{path: ".gem/credentials"},
	{path: ".cargo/credentials"},
	{path: ".cargo/credentials.toml"},
	{path: ".composer/auth.json"},
	{path: ".config/composer/auth.json"},
	{path: ".npmrc", credential: regexp.MustCompile(`_auth|_password`)},
	{path: ".yarnrc.yml", credential: regexp.MustCompile(`npmAuth(?:Token|Ident)`)},
	{path: ".m2/settings.xml", credential: regexp.MustCompile(`<(?:password|passphrase)>`)},
	{path: ".gradle/gradle.properties", credential: regexp.MustCompile(`(?i)password|token|secret`)},
}

// userPatterns are the patterns of the files that the user protects, and allows.
type userPatterns struct{ protected, allowed []string }

func isNamedBy(patterns []string, name string) bool {
	name = strings.TrimPrefix(filepath.ToSlash(name), "/")
	parts := strings.Split(name, "/")
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		pattern = strings.TrimPrefix(pattern, "/")
		depth := strings.Count(pattern, "/")
		if depth == 0 || strings.HasSuffix(pattern, "/") {
			return config.MatchPattern(pattern, name)
		}
		// Like credentialFiles, a path is matched by its end.
		return config.MatchPattern(pattern, strings.Join(parts[max(0, len(parts)-1-depth):], "/"))
	})
}

// secretIn says what the file holds, or nothing for one that is missing or
// harmless. A link counts under both names, but is allowed only by the name of
// what it leads to, because an agent can make one.
func (u userPatterns) secretIn(file string) string {
	target, err := filepath.EvalSymlinks(file)
	if err != nil {
		return ""
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() || isNamedBy(u.allowed, target) {
		return ""
	}
	if isNamedBy(u.protected, target) || isNamedBy(u.protected, file) {
		return "secrets"
	}
	if isSample(target) {
		return ""
	}
	if secret := secretNamed(target); secret != "" {
		return secret
	}
	if secret := secretNamed(file); secret != "" {
		return secret
	}
	return secretInContents(target)
}

func isSample(name string) bool {
	parts := strings.Split(strings.ToLower(filepath.Base(name)), ".")
	return slices.ContainsFunc(parts[1:], func(part string) bool { return slices.Contains(sampleSuffixes, part) })
}

func (u userPatterns) secretNamed(name string) string {
	switch {
	case isNamedBy(u.allowed, name):
		return ""
	case isNamedBy(u.protected, name):
		return "secrets"
	}
	return secretNamed(name)
}

// secretNamed needs only the name, so it also judges a file in a Git commit.
func secretNamed(name string) string {
	name = strings.ToLower(filepath.ToSlash(name))
	base := name[strings.LastIndexByte(name, '/')+1:]
	switch {
	case isSample(base):
		return ""
	case base == ".env" || strings.HasPrefix(base, ".env."):
		return "secrets"
	case sshKeyName.MatchString(base) || slices.Contains(keyStores, filepath.Ext(base)):
		return "a private key"
	}
	for _, file := range credentialFiles {
		if file.credential == nil && isAtEndOf(name, file.path) {
			return "credentials"
		}
	}
	return ""
}

func isAtEndOf(name, end string) bool { return name == end || strings.HasSuffix(name, "/"+end) }

// secretInContents reads the file: a key can have any name, and a .pem file is
// often a public certificate.
func secretInContents(name string) string {
	file, err := os.Open(name)
	if err != nil {
		return ""
	}
	defer file.Close()
	text, _ := io.ReadAll(io.LimitReader(file, sniffedBytes))
	at := privateKeyHeader.FindIndex(text)
	if at != nil && (slices.Contains(keyFiles, strings.ToLower(filepath.Ext(name))) || strings.TrimSpace(string(text[:at[0]])) == "") {
		return "a private key"
	}
	path := strings.ToLower(filepath.ToSlash(name))
	for _, file := range credentialFiles {
		if file.credential != nil && isAtEndOf(path, file.path) && file.credential.Match(text) {
			return "credentials"
		}
	}
	return ""
}
