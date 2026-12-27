package config

import (
	"fmt"
	"net"
	"os"
	"strings"
)

const (
	AllowUnauthenticatedNetworkFlag = "allow-unauthenticated-network"
	AllowUnauthenticatedNetworkEnv  = "HUNKYARD_ALLOW_UNAUTHENTICATED_NETWORK"
)

func IsLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func NeedsUnauthenticatedNetworkAck(host, publicURL string) bool {
	if strings.TrimSpace(publicURL) != "" {
		return true
	}
	if host == "" {
		return false
	}
	return !IsLoopbackHost(host)
}

func EnvAllowsUnauthenticatedNetwork() bool {
	v := strings.TrimSpace(os.Getenv(AllowUnauthenticatedNetworkEnv))
	switch strings.ToLower(v) {
	case "", "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func ErrUnauthenticatedNetwork(host, publicURL string) error {
	reason := fmt.Sprintf("listen host %q", host)
	if strings.TrimSpace(publicURL) != "" {
		reason = fmt.Sprintf("public URL %q", publicURL)
		if !IsLoopbackHost(host) {
			reason = fmt.Sprintf("listen host %q and public URL %q", host, publicURL)
		}
	}
	return fmt.Errorf(
		"refusing unauthenticated network exposure (%s).\n\n"+
			"  Hunkyard has no network authentication. Anyone who can reach the port can\n"+
			"  read review/repo files and write comments (including agent-triggering ones).\n\n"+
			"  Prefer keeping the listen host on loopback and reaching Hunkyard via:\n"+
			"    • SSH local forward:  ssh -L 5000:127.0.0.1:5000 …\n"+
			"    • Tailscale Serve / a reverse proxy to 127.0.0.1\n"+
			"  For Docker, bind Hunkyard with --host 0.0.0.0 and publish the host port\n"+
			"  on loopback: -p 127.0.0.1:5000:5000 (the opt-in below is still required).\n\n"+
			"  To proceed deliberately on a trusted network, pass:\n"+
			"    --%s\n"+
			"  or set %s=1",
		reason,
		AllowUnauthenticatedNetworkFlag,
		AllowUnauthenticatedNetworkEnv,
	)
}

// The DNS-rebinding defense shared by the review server and the page servers
// beside it. A non-loopback listen host (the default 0.0.0.0, for Docker) also
// accepts IP literals and its own name, since a rebinding page always arrives
// under a DNS name of its own.
func HostAllowed(listenHost, publicHost, hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if publicHost != "" && strings.EqualFold(host, publicHost) {
		return true
	}
	if listenHost == "" || IsLoopbackHost(host) {
		return true
	}
	if IsLoopbackHost(listenHost) {
		return false
	}
	return net.ParseIP(host) != nil || strings.EqualFold(host, listenHost)
}
