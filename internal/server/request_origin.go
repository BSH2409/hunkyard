package server

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type requestSource int

const (
	sourceNoPage requestSource = iota
	sourceReviewPage
	sourceOtherPage
)

// Browsers send Sec-Fetch-Site only to HTTPS and loopback addresses. Elsewhere,
// such as a LAN address over HTTP, Origin decides; they add it to every
// state-changing request, but not to a plain same-origin GET.
func sourceOf(r *http.Request) requestSource {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin":
		return sourceReviewPage
	case "":
	default:
		return sourceOtherPage
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return sourceNoPage
	}
	if u, err := url.Parse(origin); err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host) {
		return sourceReviewPage
	}
	return sourceOtherPage
}

func crossOriginWrite(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return sourceOf(r) == sourceOtherPage
}

func crossOriginForbiddenMessage(r *http.Request) string {
	return fmt.Sprintf(
		"Forbidden: cross-origin browser request rejected (Sec-Fetch-Site: %q, Origin: %q, Host: %q). A reverse proxy must pass on the browser's Host header.",
		r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Origin"), r.Host,
	)
}
