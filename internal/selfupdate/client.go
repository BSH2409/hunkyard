package selfupdate

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"time"
)

// releaseHosts are the only hosts the updater connects to: the release pages
// and the storage GitHub redirects release downloads to.
var releaseHosts = []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"}

// newAllowlistedClient returns a client that reaches only hosts, over HTTPS,
// without a proxy. It is built from a fresh transport: the process default
// transport stays local-only.
func newAllowlistedClient(hosts []string, tlsConfig *tls.Config) *http.Client {
	if tlsConfig == nil {
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	transport := &http.Transport{
		Proxy:               nil,
		TLSClientConfig:     tlsConfig,
		TLSHandshakeTimeout: 15 * time.Second,
		ForceAttemptHTTP2:   true,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(address)
			if err != nil || !slices.Contains(hosts, host) {
				return nil, fmt.Errorf("%s is not an update host", host)
			}
			return dialer.DialContext(ctx, network, address)
		},
	}
	checkURL := func(r *http.Request) error {
		if r.URL.Scheme != "https" {
			return errors.New("update downloads require HTTPS")
		}
		if !slices.Contains(hosts, r.URL.Hostname()) {
			return fmt.Errorf("%s is not an update host", r.URL.Hostname())
		}
		return nil
	}
	return &http.Client{
		Timeout: 10 * time.Minute,
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := checkURL(r); err != nil {
				return nil, err
			}
			return transport.RoundTrip(r)
		}),
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return checkURL(r)
		},
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
