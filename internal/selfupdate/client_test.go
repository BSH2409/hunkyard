package selfupdate

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/localonly"
)

func testReleaseServer(t *testing.T, handler http.Handler) (releaseServer, *httptest.Server) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	tlsConfig := srv.Client().Transport.(*http.Transport).TLSClientConfig
	return releaseServer{baseURL: srv.URL, client: newAllowlistedClient([]string{"127.0.0.1"}, tlsConfig)}, srv
}

func TestClientRefusesUnlistedHost(t *testing.T) {
	client := newAllowlistedClient([]string{"github.com"}, nil)
	_, err := client.Get("https://example.com/")
	if err == nil || !strings.Contains(err.Error(), "not an update host") {
		t.Fatalf("Get example.com: %v", err)
	}
}

func TestClientRefusesPlainHTTP(t *testing.T) {
	client := newAllowlistedClient([]string{"127.0.0.1"}, nil)
	if _, err := client.Get("http://127.0.0.1:1/"); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("Get http: %v", err)
	}
}

func TestClientRefusesRedirectOffList(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/off-list", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.test/x", http.StatusFound)
	})
	mux.HandleFunc("/plain", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1/x", http.StatusFound)
	})
	r, _ := testReleaseServer(t, mux)
	for path, want := range map[string]string{"/off-list": "not an update host", "/plain": "HTTPS"} {
		_, err := r.client.Get(r.baseURL + path)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("redirect %s: %v, want %q", path, err, want)
		}
	}
}

func TestLatestVersionFollowsRedirect(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/tag/v2.1.0", http.StatusFound)
	})
	mux.HandleFunc("/tag/v2.1.0", func(w http.ResponseWriter, r *http.Request) {})
	r, _ := testReleaseServer(t, mux)
	got, err := r.resolveLatestVersion(context.Background())
	if err != nil || got != "v2.1.0" {
		t.Fatalf("resolveLatestVersion = %q, %v", got, err)
	}
}

func TestLatestVersionRejectsOddTag(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/tag/nightly", http.StatusFound)
	})
	mux.HandleFunc("/tag/nightly", func(w http.ResponseWriter, r *http.Request) {})
	r, _ := testReleaseServer(t, mux)
	if _, err := r.resolveLatestVersion(context.Background()); err == nil {
		t.Fatal("accepted tag nightly")
	}
}

func TestDownloadReleaseFileCapsSize(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/download/v2.1.0/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", 100)))
	})
	r, _ := testReleaseServer(t, mux)
	if data, err := r.downloadReleaseFile(context.Background(), "v2.1.0", "checksums.txt", 100); err != nil || len(data) != 100 {
		t.Fatalf("download = %d bytes, %v", len(data), err)
	}
	if _, err := r.downloadReleaseFile(context.Background(), "v2.1.0", "checksums.txt", 99); err == nil {
		t.Fatal("oversized file accepted")
	}
	if _, err := r.downloadReleaseFile(context.Background(), "v2.1.0", "missing.txt", 99); err == nil {
		t.Fatal("404 accepted")
	}
}

func TestLocalOnlyStillInForce(t *testing.T) {
	localonly.Install()
	_ = newAllowlistedClient(releaseHosts, &tls.Config{MinVersion: tls.VersionTLS12})
	_ = githubReleases()
	_, err := http.Get("https://github.com/")
	if err == nil || !strings.Contains(err.Error(), "local-only") {
		t.Fatalf("default client reached github.com: %v", err)
	}
}
