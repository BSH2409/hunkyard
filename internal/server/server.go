package server

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/BSH2409/hunkyard/internal/localonly"
	"io"
	"io/fs"
	"log"
	"math"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/comment"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/diff"
	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/prompt"
	"github.com/BSH2409/hunkyard/internal/review"
	"github.com/BSH2409/hunkyard/internal/selfupdate"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

// sseHeartbeatInterval is the cadence for SSE keepalive comments. It's a var
// so tests can shrink it. 30s comfortably under the server's 60s IdleTimeout.
var sseHeartbeatInterval = 30 * time.Second

// agentScriptFiles lists the JS files injected into live/preview iframes.
// Used by server.go (route registration), preview.go (relative script tags),
// and proxy.go (absolute script tags). Order matters: protocol first, then
// helpers, then the main agent entry point last.
var AgentScriptFiles = []string{
	"agent-protocol.js",
	"agent-anchor-utils.js",
	"agent-scroll-utils.js",
	"agent-marker-overlay.js",
	"agent-mutation-batcher.js",
	"agent-resolution.js",
	"agent-reanchor-state.js",
	"snapdom.min.js",
	"agent-pin-marker.js",
	"agent-capture.js",
	"agent-area.js",
	"hunkyard-agent.js",
}

// Server handles HTTP requests for the hunkyard review UI.
type Server struct {
	discussionMu        sync.Mutex
	localOnly           bool
	owner               *feedback.Owner
	ownerReviewID       string
	ownerGeneration     string
	reviewMu            sync.Mutex
	publishedBaselineMu sync.Mutex
	publishedBaseline   publishedBaseline
	session             atomic.Pointer[Session]
	mux                 *http.ServeMux
	assets              fs.FS
	prInfo              *PRInfo
	prInfoMu            sync.RWMutex
	author              string
	agentCmd            string
	currentVersion      string
	installationSource  string
	staleIntegrations   []StaleIntegration
	missingIntegrations []string
	port                int
	status              *Status
	initErr             atomic.Pointer[error]
	projectDir          string
	homeDir             string
	cfg                 Config
	configConfigured    bool
	reviewPath          string
	// inFlight counts requests being served, excluding the event stream and
	// the feedback waits (longLivedRequest); a review never pauses with one
	// in flight. The plan hook's /api/review-cycle long-poll is counted on
	// purpose: an agent blocked on it is mid-review.
	inFlight atomic.Int32
	// pausing is set once the idle monitor commits to a pause; requests
	// arriving after that are refused.
	pausing atomic.Bool
	// approvalArmedAt is when the review was approved (unix nanoseconds; 0
	// when not approved), approvalClean whether that approval left no
	// unresolved comments, lastOwnerRequest when the owner last called a
	// feedback endpoint, and closedAfterApproval is set once the approval
	// monitor stops the daemon (approval_close.go).
	approvalArmedAt     atomic.Int64
	approvalClean       atomic.Bool
	lastOwnerRequest    atomic.Int64
	closedAfterApproval atomic.Bool
	cliArgs             []string     // positional file args; flags (--pr, --range, etc.) are not preserved
	prList              *PRListCache // 60s cache for picker "Other PRs"

	// listenHost is the host the server is bound to (e.g. "127.0.0.1" or
	// "0.0.0.0"). Set via SetListenHost after construction. When set to a
	// loopback address, ServeHTTP enforces that the request Host header is
	// also a loopback hostname, blocking DNS-rebinding attacks — unless
	// SetPublicURL was called with a reverse-proxy hostname (e.g. tailscale serve).
	listenHost string
	// publicURLHost is the hostname from --public-url / HUNKYARD_PUBLIC_URL, allowed
	// through the DNS-rebinding guard when requests arrive via a reverse proxy.
	publicURLHost string

	// shutdownCtx is the daemon's signal-handled context; child operations
	// (e.g. runAgentCmd subprocesses) derive their context from this so a
	// SIGINT/SIGTERM cancels them instead of leaking. Set via
	// SetShutdownCtx; nil in tests, in which case a background context is used.
	shutdownCtx context.Context
	// stopDaemon cancels shutdownCtx. Set via SetStopFunc; nil in tests.
	stopDaemon func()
	// bgWG tracks long-running background goroutines (e.g. agent subprocess
	// runners) that must complete before the daemon writes the review file
	// during shutdown. The shutdown path Wait()s on this with a timeout.
	bgWG sync.WaitGroup

	// sessionStartedAt records when the daemon started, used by stats recording.
	sessionStartedAt time.Time
	// statsRecorded is set after the first stats write so shutdown doesn't
	// double-count. Accessed only from handleFinish (serialized by HTTP) and
	// the shutdown path (after the server has stopped), so no mutex needed.
	statsRecorded bool

	// codeFontFamilies is populated on the first /api/code-fonts request. Scanning
	// font files can be relatively expensive, so keep it per daemon rather than
	// repeating it whenever the Settings panel is opened.
	codeFontFamiliesMu     sync.Mutex
	codeFontFamiliesLoaded bool
	codeFontFamilies       []string
	codeFontDiscovery      func() ([]string, error)
}

// NewServer creates a Server with the given session and configuration.
func NewServer(session *Session, frontendFS embed.FS, author string, currentVersion string, port int, agentCmd string) (*Server, error) {
	s := &Server{assets: frontendFS, author: author, agentCmd: agentCmd, currentVersion: currentVersion, installationSource: buildinfo.InstallSource(), port: port, prList: &PRListCache{}, codeFontDiscovery: discoverCodeFontFamilies}
	if session != nil {
		s.storeSession(session)
	}

	mux := http.NewServeMux()

	// Endpoints that work without a ready session
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/owner/challenge", s.handleOwnerChallenge)

	// Preview-mode routes — NOT wrapped in withReady (page loads before session).
	mux.HandleFunc("/preview", s.serveIndexHTML())

	// Theme preview page — static samples, no session needed.
	mux.HandleFunc("/themes", s.serveHTML("themes.html"))

	// Review inbox — every review on this machine; no session needed.
	mux.HandleFunc("/inbox", s.serveHTML("inbox.html"))
	mux.HandleFunc("/api/inbox", s.handleInbox)
	mux.HandleFunc("/api/inbox/resume", s.handleInboxResume)
	mux.HandleFunc("/api/inbox/state", s.withReady(s.handleInboxState))

	// Live-mode routes — NOT wrapped in withReady.
	mux.HandleFunc("/live", s.serveIndexHTML())
	for _, f := range AgentScriptFiles {
		if f == "hunkyard-agent.js" {
			mux.HandleFunc("/"+f, s.handleHunkyardAgentJS)
		} else {
			mux.HandleFunc("/"+f, s.serveEmbeddedJS(f))
		}
	}
	mux.HandleFunc("/agent-marker.css", s.serveEmbeddedCSS("agent-marker.css"))
	mux.HandleFunc("/live-mode-pin-filter.js", s.serveEmbeddedJS("live-mode-pin-filter.js"))
	mux.HandleFunc("/live-mode-resolution-gate.js", s.serveEmbeddedJS("live-mode-resolution-gate.js"))
	mux.HandleFunc("/live-mode-drift-tray.js", s.serveEmbeddedJS("live-mode-drift-tray.js"))
	mux.HandleFunc("/live-mode-pin-state.js", s.serveEmbeddedJS("live-mode-pin-state.js"))
	mux.HandleFunc("/live-mode-thread-scroll.js", s.serveEmbeddedJS("live-mode-thread-scroll.js"))
	mux.HandleFunc("/live-mode-reanchor-click.js", s.serveEmbeddedJS("live-mode-reanchor-click.js"))
	mux.HandleFunc("/live-mode-reanchor-put.js", s.serveEmbeddedJS("live-mode-reanchor-put.js"))
	mux.HandleFunc("/live-mode-deeplink.js", s.serveEmbeddedJS("live-mode-deeplink.js"))
	mux.HandleFunc("/live-mode-round-resolve.js", s.serveEmbeddedJS("live-mode-round-resolve.js"))
	mux.HandleFunc("/live-mode-round-tooltip.js", s.serveEmbeddedJS("live-mode-round-tooltip.js"))
	mux.HandleFunc("/live-mode.menu-controller.js", s.serveEmbeddedJS("live-mode.menu-controller.js"))
	mux.HandleFunc("/hunkyard-settings-panes.js", s.serveEmbeddedJS("hunkyard-settings-panes.js"))

	// Session-dependent endpoints (guarded by withReady middleware)
	mux.HandleFunc("/api/review-cycle", s.withReady(s.handleReviewCycle))
	mux.HandleFunc("/api/feedback/learn", s.withReady(s.handleFeedbackLearn))
	mux.HandleFunc("/api/feedback/skills", s.withReady(s.handleSkillRegistration))
	mux.HandleFunc("/api/skills", s.withReady(s.handleSkillCatalog))
	mux.HandleFunc("/api/feedback/await", s.withReady(s.handleFeedbackAwait))
	mux.HandleFunc("/api/feedback/ack", s.withReady(s.handleFeedbackAck))
	mux.HandleFunc("/api/feedback/round", s.withReady(s.handleFeedbackRound))
	mux.HandleFunc("/api/feedback/ask", s.withReady(s.handleFeedbackAsk))
	mux.HandleFunc("/api/decisions", s.withReady(s.handleDecisions))
	mux.HandleFunc("/api/decisions/", s.withReady(s.handleDecisions))
	mux.HandleFunc("/api/config", s.withReady(s.handleConfig))
	mux.HandleFunc("/api/code-fonts", s.withReady(s.handleCodeFonts))
	mux.HandleFunc("/api/session", s.withReady(s.handleSession))
	mux.HandleFunc("/api/project-prompts/trust", s.withReady(s.handleProjectPromptTrust))
	mux.HandleFunc("/api/finish", s.withReady(s.handleFinish))
	mux.HandleFunc("/api/shutdown", s.handleShutdown)
	mux.HandleFunc("/api/events", s.withReady(s.handleEvents))
	mux.HandleFunc("/api/wait-for-event", s.withReady(s.handleWaitForEvent))
	mux.HandleFunc("/api/round-complete", s.withReady(s.handleRoundComplete))
	mux.HandleFunc("/api/rounds", s.withReady(s.handleRounds))
	mux.HandleFunc("/api/annotations", s.withReady(s.handleAnnotations))
	mux.HandleFunc("/api/focus", s.withReady(s.handleFocus))
	mux.HandleFunc("/api/picker", s.withReady(s.handlePicker))
	mux.HandleFunc("/api/discussion", s.withReady(s.handleDiscussion))
	mux.HandleFunc("/api/agent/request", s.withReady(s.handleAgentRequest))
	mux.HandleFunc("/api/branches", s.withReady(s.handleBranches))
	mux.HandleFunc("/api/base-branch", s.withReady(s.handleBaseBranch))
	mux.HandleFunc("/api/refresh", s.withReady(s.handleRefresh))
	mux.HandleFunc("/api/activity", s.withReady(s.handleActivity))
	mux.HandleFunc("/api/commits", s.withReady(s.handleCommits))
	mux.HandleFunc("/api/comments", s.withReady(s.handleReviewComments))
	mux.HandleFunc("/api/review-comment/", s.withReady(s.handleReviewCommentByID))
	mux.HandleFunc("/api/files/list", s.withReady(s.handleFilesList))
	mux.HandleFunc("/api/files/search-data", s.withReady(s.handleSearchData))
	mux.HandleFunc("/api/files/comments", s.withReady(s.handleAllFileComments))

	// File-scoped endpoints (use ?path= query param)
	mux.HandleFunc("/api/file", s.withReady(s.handleFile))
	mux.HandleFunc("/api/file/diff", s.withReady(s.handleFileDiff))
	mux.HandleFunc("/api/file/image", s.withReady(s.handleFileImage))
	mux.HandleFunc("/api/file/impact", s.withReady(s.handleFileImpact))
	mux.HandleFunc("/api/file/comments", s.withReady(s.handleFileComments))
	mux.HandleFunc("/api/comment/", s.withReady(s.handleCommentByID))

	// Attachment upload (POST) and serving (GET /api/attachments/{filename}).
	// The trailing slash form ServeMux uses means the bare /api/attachments
	// path is matched by the same handler; we route on method + presence of
	// a suffix so both upload and fetch live in one place. Markdown stores
	// the relative form `attachments/<uuid>.<ext>`; the frontend rewrites
	// to /api/attachments/<uuid>.<ext> at render time so this URL space is
	// only ever hit through the rewrite hook (or direct curl).
	mux.HandleFunc("/api/attachments", s.withReady(s.handleAttachments))
	mux.HandleFunc("/api/attachments/", s.withReady(s.handleAttachments))

	// Static file serving (repo files need session; embedded assets do not)
	mux.HandleFunc("/files/", s.withReady(s.handleFiles))
	mux.Handle(precompressedPrefix, servePrecompressed(frontendFS))
	// KaTeX fonts: Go's built-in MIME table lacks .woff2, and the OS table
	// (mime.types, the Windows registry) may too.
	_ = mime.AddExtensionType(".woff2", "font/woff2")
	mux.Handle("/", http.FileServer(http.FS(frontendFS)))

	s.mux = mux
	return s, nil
}

// SetListenHost records the host the server is bound to. Call once after
// construction, before serving requests. When the host is a loopback address,
// ServeHTTP rejects requests whose Host header is not also a loopback address,
// preventing DNS-rebinding attacks. When the host is non-loopback (e.g.
// "0.0.0.0"), the check is skipped — the user has explicitly opted into
// network exposure.
func (s *Server) SetListenHost(host string) {
	s.listenHost = host
}

// SetPublicURL records the user-facing base URL (e.g. https://machine.ts.net).
// When set, requests whose Host header matches the URL hostname are allowed even
// if the server is bound to loopback — needed for tailscale serve and similar proxies.
func (s *Server) SetPublicURL(publicURL string) {
	s.publicURLHost = config.PublicURLHost(publicURL)
}

// isLoopbackHost reports whether host (no port) is a loopback address.
func isLoopbackHost(host string) bool {
	return config.IsLoopbackHost(host)
}

// hostAllowed returns true if the request is allowed to proceed: the DNS-
// rebinding defense. A loopback bind accepts only loopback Host headers. Any
// other bind (the default 0.0.0.0, for Docker) also accepts IP literals and
// its own listen host, since a rebinding page always arrives under a DNS name
// of its own; other names need --public-url.
func (s *Server) hostAllowed(r *http.Request) bool {
	return config.HostAllowed(s.listenHost, s.publicURLHost, r.Host)
}

func requestHost(hostport string) string {
	host := hostport
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else {
		// SplitHostPort fails when there's no port (e.g. "Host: [::1]").
		// Strip IPv6 brackets so ParseIP can recognise the address.
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	return host
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", localonly.ReviewPolicy(requestHost(r.Host)))
	w.Header().Set("Referrer-Policy", "no-referrer")
	if s.localOnly && r.URL.Path == "/api/agent/request" {
		http.Error(w, "local-only build: remote integration is unavailable", http.StatusForbidden)
		return
	}

	if !s.hostAllowed(r) {
		http.Error(w, s.hostForbiddenMessage(r), http.StatusForbidden)
		return
	}
	// CSRF defense for browser clients: modern browsers always send
	// Sec-Fetch-Site on requests they initiate. Cross-site values mean the
	// request came from another origin (e.g. evil.com → 127.0.0.1). Missing
	// header = non-browser client (CLI, curl, agent) — allow. same-origin =
	// Hunkyard UI on this port — allow. DNS-rebinding is handled by hostAllowed.
	if !secFetchSiteAllowed(r) {
		http.Error(w, secFetchSiteForbiddenMessage(r), http.StatusForbidden)
		return
	}
	if (strings.HasPrefix(r.URL.Path, "/api/feedback/") || (s.owner != nil && (r.URL.Path == "/api/review-cycle" || r.URL.Path == "/api/round-complete"))) && (s.owner == nil || s.owner.Verify(r.Header.Get(feedback.OwnerHeader)) != nil) {
		http.Error(w, "review owner verification failed", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/feedback/") {
		s.lastOwnerRequest.Store(time.Now().UnixNano())
	}
	s.markRequestActivity(r)
	if !longLivedRequest(r.URL.Path) {
		s.inFlight.Add(1)
		defer s.inFlight.Add(-1)
		if s.pausing.Load() {
			http.Error(w, "review is pausing", http.StatusServiceUnavailable)
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// longLivedRequest names requests that stay open by design (the event
// stream and the waits for feedback); they do not hold off a pause.
func longLivedRequest(path string) bool {
	switch path {
	case "/api/events", "/api/wait-for-event", "/api/feedback/await":
		return true
	}
	return false
}

// markRequestActivity keeps the review awake for anything that changes it:
// comments, replies, learn/ack, round-complete, publishing. Reads (including
// the agent's await polling) and shutdown do not count.
func (s *Server) markRequestActivity(r *http.Request) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || !strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api/shutdown" {
		return
	}
	if sess := s.session.Load(); sess != nil {
		sess.MarkActivity(r.URL.Path)
	}
}

// hostForbiddenMessage explains a hostAllowed rejection so a reverse-proxy /
// --public-url misconfig is diagnosable from the 403 body.
func (s *Server) hostForbiddenMessage(r *http.Request) string {
	host := requestHost(r.Host)
	if s.publicURLHost == "" {
		return fmt.Sprintf(
			"Forbidden: request Host %q does not match loopback (set --public-url if reaching Hunkyard via a reverse proxy)",
			host,
		)
	}
	return fmt.Sprintf(
		"Forbidden: request Host %q does not match loopback or --public-url %q",
		host, s.publicURLHost,
	)
}

// secFetchSiteForbiddenMessage explains a secFetchSiteAllowed rejection.
func secFetchSiteForbiddenMessage(r *http.Request) string {
	return fmt.Sprintf(
		"Forbidden: cross-origin browser request rejected (Sec-Fetch-Site: %q)",
		r.Header.Get("Sec-Fetch-Site"),
	)
}

// secFetchSiteAllowed reports whether a request is allowed under the CSRF policy.
// Safe methods (GET/HEAD/OPTIONS) always pass. For state-changing methods:
// absent Sec-Fetch-Site is allowed (CLI/curl); "same-origin" is allowed (UI);
// any other value (notably "cross-site") is rejected.
func secFetchSiteAllowed(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	site := r.Header.Get("Sec-Fetch-Site")
	if site == "" {
		return true
	}
	return site == "same-origin"
}

// requireReady returns false and writes a 503 or 500 response if the server
// is not yet initialized. Handlers that depend on session data call this first.
func (s *Server) requireReady(w http.ResponseWriter) bool {
	if s.session.Load() != nil {
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	if errPtr := s.initErr.Load(); errPtr != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{
			"status":  "error",
			"message": (*errPtr).Error(),
		})
		return false
	}
	w.Header().Set("Retry-After", "1")
	w.WriteHeader(http.StatusServiceUnavailable)
	json.NewEncoder(w).Encode(map[string]string{
		"status":  "loading",
		"message": "Initializing...",
	})
	return false
}

// withReady wraps a handler so that requireReady is checked before the handler
// runs. Routes that depend on an initialized session use this at registration.
func (s *Server) withReady(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.requireReady(w) {
			return
		}
		next(w, r)
	}
}

// SetShutdownCtx wires the daemon's signal-handled context into the server so
// background goroutines can react to shutdown. Call this once during daemon
// startup, before any handler can fire. Tests that don't run a real daemon may
// leave it unset; effectiveCtx then falls back to context.Background().
func (s *Server) SetShutdownCtx(ctx context.Context) {
	s.shutdownCtx = ctx
}

// SetStopFunc wires the cancel func of the daemon's shutdown context, which
// POST /api/shutdown calls.
func (s *Server) SetStopFunc(stop func()) {
	s.stopDaemon = stop
}

// effectiveCtx returns the daemon shutdown ctx if set, otherwise a background
// ctx. Used by background goroutines so test paths (which don't run a real
// daemon and never call SetShutdownCtx) keep working.
func (s *Server) effectiveCtx() context.Context {
	if s.shutdownCtx != nil {
		return s.shutdownCtx
	}
	return context.Background()
}

// WaitBackground blocks until all tracked background goroutines (currently:
// agent subprocess runners) have returned, or until timeout elapses. Returns
// true on clean drain, false on timeout. Called from the daemon shutdown path
// to give in-flight agent runs a chance to post their replies before
// session.WriteFiles() persists the final state.
func (s *Server) WaitBackground(timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		s.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// SetSession attaches a fully initialized session and marks the server as ready.
// Uses atomic.Pointer to ensure the session pointer is visible to all goroutines
// immediately after store, which is critical on weakly-ordered architectures (ARM64).
//
// Also flips the session's sessionStarted flag so Session.review.LoadHunkyardJSON can
// enforce its pre-SetSession-only lock contract (see plan v4 §Lock discipline).
//
// Ordering matters: sessionStarted MUST be stored BEFORE the session pointer
// is published. After s.session.Store, withReady (and any goroutine that
// observes the session pointer) can call session methods immediately. If
// sessionStarted were still 0 at that moment, a code path that reaches
// review.LoadHunkyardJSON would falsely believe it's pre-SetSession and skip the guard.
func (s *Server) SetSession(session *Session) {
	if session != nil {
		session.MarkSessionStarted()
	}
	s.storeSession(session)
	s.recordSessionStart(session)
}

func (s *Server) storeSession(session *Session) {
	if session != nil {
		session.SetOnDeletedCommentForgotten(s.removePinAttachments)
	}
	s.session.Store(session)
}

// SetPRInfo updates the PR metadata after the session is already ready.
func (s *Server) SetPRInfo(prInfo *PRInfo) {
	s.prInfoMu.Lock()
	s.prInfo = prInfo
	s.prInfoMu.Unlock()
}

// SetInitErr records a fatal initialization error. Subsequent API calls
// return 500 with the error message instead of retryable 503s.
func (s *Server) SetInitErr(err error) {
	e := err
	s.initErr.Store(&e)
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) { //nolint:gocyclo // Response reflects multiple independent runtime capabilities.
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sess := s.session.Load()
	resp := map[string]interface{}{
		"local_only":          s.localOnly,
		"version":             strings.TrimPrefix(s.currentVersion, "v"),
		"installation_source": s.installationSource,
		"latest_version":      selfupdate.AvailableRelease(s.currentVersion),
		"author":              s.author,
		"agent_cmd_enabled":   s.agentCmd != "",
		"agent_name":          agentName(s.agentCmd),
		"agent_cmd":           s.agentCmd,

		// Review file path
		"review_path": s.reviewPath,

		// Config pass-throughs for frontend suppression
		"no_integration_check": s.cfg.NoIntegrationCheck,

		// Glob patterns the frontend auto-marks viewed (collapsed) once per launch
		"auto_viewed_patterns": s.cfg.AutoViewedPatterns,
		"risk_patterns":        s.cfg.RiskPatterns,

		// Initial view for files with a Document/Diff toggle (markdown) in
		// git mode: "document" forces document view, anything else keeps the
		// historical default (diff in git mode, document in file mode).
		"default_markdown_view": s.cfg.DefaultMarkdownView,

		// Available integrations (always included)
		"integrations_available": availableIntegrations(),
	}
	// Auto-close-after-approve delay, in ms. Omitted entirely when unset (or
	// negative) so the frontend's "key absent" check stays simple.
	if ms, enabled := s.cfg.CloseOnApproveAfterMsEnabled(); enabled {
		resp["close_on_approve_after_ms"] = ms
	}

	// Integration detection
	s.addIntegrationStatus(resp)

	for k, v := range s.projectPromptTrustPayload() {
		resp[k] = v
	}
	if sess != nil && s.projectPromptsUntrusted() {
		resp["project_prompt_preview"] = s.renderProjectPromptPreview(sess)
	}

	if sess != nil && sess.ReviewType != "" {
		resp["review_type"] = sess.ReviewType
	}

	if len(s.staleIntegrations) > 0 {
		type staleInfo struct {
			Agent    string `json:"agent"`
			Location string `json:"location"`
			Hint     string `json:"hint"`
			Hash     string `json:"hash,omitempty"`
		}
		var items []staleInfo
		seen := make(map[string]bool)
		for _, sf := range s.staleIntegrations {
			if seen[sf.Hint] {
				continue
			}
			seen[sf.Hint] = true
			items = append(items, staleInfo(sf))
		}
		resp["stale_integrations"] = items
	}
	if len(s.missingIntegrations) > 0 {
		resp["missing_integrations"] = s.missingIntegrations
	}
	s.prInfoMu.RLock()
	prInfo := s.prInfo
	s.prInfoMu.RUnlock()
	if prInfo != nil {
		resp["pr_url"] = prInfo.URL
		resp["pr_number"] = prInfo.Number
		resp["pr_title"] = prInfo.Title
		resp["pr_is_draft"] = prInfo.IsDraft
		resp["pr_state"] = prInfo.State
		resp["pr_body"] = prInfo.Body
		resp["pr_base_ref"] = prInfo.BaseRefName
		resp["pr_head_ref"] = prInfo.HeadRefName
		resp["pr_additions"] = prInfo.Additions
		resp["pr_deletions"] = prInfo.Deletions
		resp["pr_changed_files"] = prInfo.ChangedFiles
		resp["pr_author"] = prInfo.AuthorName
		resp["pr_created_at"] = prInfo.CreatedAt
	}
	writeJSON(w, resp)
}

// handleCodeFonts discovers installed coding fonts only when the user opens
// Settings. Keeping this out of /api/config avoids delaying normal startup.
func (s *Server) handleCodeFonts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.codeFontFamiliesMu.Lock()
	if !s.codeFontFamiliesLoaded {
		families := []string{}
		var err error
		if s.codeFontDiscovery != nil {
			families, err = s.codeFontDiscovery()
		}
		if err != nil {
			s.codeFontFamiliesMu.Unlock()
			http.Error(w, "Code font discovery failed", http.StatusServiceUnavailable)
			return
		}
		if families == nil {
			families = []string{}
		}
		s.codeFontFamilies = families
		s.codeFontFamiliesLoaded = true
	}
	families := s.codeFontFamilies
	s.codeFontFamiliesMu.Unlock()
	writeJSON(w, map[string][]string{"code_fonts": families})
}

// addIntegrationStatus populates integration detection fields in the config response.
func (s *Server) addIntegrationStatus(resp map[string]interface{}) {
	if s.cfg.NoIntegrationCheck {
		resp["integrations"] = []IntegrationStatus{}
		resp["any_integration_installed"] = false
		return
	}
	integrations := detectInstalledIntegrations(s.projectDir, s.homeDir)
	resp["integrations"] = integrations
	resp["any_integration_installed"] = len(integrations) > 0
}

// parseRoundParam extracts and validates the ?round=N query parameter.
//
// Returns:
//   - (0, false, true): the parameter is absent or empty — caller should not
//     apply any round filter (back-compat: pre-feature clients omit it).
//   - (N, true, true):  parsed round >= 1 — caller may apply the filter.
//   - (0, false, false): invalid — the function has already written a 400
//     response and the caller MUST return without writing further.
//
// All four round-aware endpoints (/api/session, /api/file, /api/file/diff,
// /api/file/comments, /api/comments) go through this helper so the contract
// stays uniform: a malformed value (e.g. "abc", "-1", "0") always yields 400.
func parseRoundParam(w http.ResponseWriter, r *http.Request) (round int, ok bool, valid bool) {
	roundStr := r.URL.Query().Get("round")
	if roundStr == "" {
		return 0, false, true
	}
	n, err := strconv.Atoi(roundStr)
	if err != nil || n < 1 {
		http.Error(w, "invalid round", http.StatusBadRequest)
		return 0, false, false
	}
	return n, true, true
}

// handleSession returns session metadata: mode, branch, file list with stats.
//
// GET /api/session[?scope=X&commit=Y&round=N]
//
// In files mode, ?round=N filters the file list to files that had a
// snapshot at that round (so files added in later rounds drop out when
// viewing an earlier point in the timeline). The round parameter is
// ignored in git/range mode.
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	round, hasRound, valid := parseRoundParam(w, r)
	if !valid {
		return
	}
	scope := r.URL.Query().Get("scope")
	commit := r.URL.Query().Get("commit")
	if !session.ValidCommitSelection(commit) {
		http.Error(w, "Bad request: commit must be a SHA or a SHA range", http.StatusBadRequest)
		return
	}
	session := s.session.Load()
	info := session.GetSessionInfoScoped(r.Context(), scope, commit)

	if hasRound && session != nil && session.Mode == "files" {
		info.Files = filterFilesAtRound(session, info.Files, round)
	}
	type liveSessionResponse struct {
		SessionInfo
		Owner      *feedback.Owner `json:"owner,omitempty"`
		ReviewType string          `json:"review_type,omitempty"`
		Origin     string          `json:"origin,omitempty"`
		ProxyPort  int             `json:"proxy_port,omitempty"`
	}
	resp := liveSessionResponse{SessionInfo: info, Owner: s.owner}
	if session != nil {
		resp.ReviewType = session.ReviewType
		resp.Origin = session.Origin
		resp.ProxyPort = session.ProxyPort
	}
	writeJSON(w, resp)
}

// serveIndexHTML returns a handler that serves the embedded index.html shell.
// Used for routes (such as /live and /preview) that all render the same shell.
func (s *Server) serveIndexHTML() http.HandlerFunc {
	return s.serveHTML("index.html")
}

// serveHTML serves an embedded HTML page at a clean path (e.g. /themes).
func (s *Server) serveHTML(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		f, err := s.assets.Open(name)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if _, err := io.Copy(w, f); err != nil {
			log.Printf("serveHTML %s: %v", name, err)
		}
	}
}

func (s *Server) handleHunkyardAgentJS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	f, err := s.assets.Open("hunkyard-agent.js")
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	io.Copy(w, f)
}

func (s *Server) serveEmbeddedJS(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		f, err := s.assets.Open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		io.Copy(w, f)
	}
}

func (s *Server) serveEmbeddedCSS(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		f, err := s.assets.Open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		io.Copy(w, f)
	}
}

// filterFilesAtRound returns the subset of files that have a snapshot recorded
// at the given round. Caller must not hold session.
func filterFilesAtRound(session *Session, files []SessionFileInfo, round int) []SessionFileInfo {
	return session.FilterFilesAtRound(files, round)
}

// handleProjectPromptTrust records the user's trust choice for project prompt hooks.
// POST /api/project-prompts/trust
// Body: {"mode":"until_change"|"always"|"defaults"}
func (s *Server) handleProjectPromptTrust(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var req struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	switch req.Mode {
	case prompt.TrustUntilChange, prompt.TrustAlways, prompt.TrustDefaults:
	default:
		http.Error(w, "invalid mode", http.StatusBadRequest)
		return
	}
	_, projectPrompts := config.LoadPromptMaps(s.projectDir)
	_, projectHooks := config.LoadHookMaps(s.projectDir)
	hash := prompt.ContentHash(projectPrompts, projectHooks, s.projectDir)
	if err := prompt.SaveTrustChoice(s.projectDir, req.Mode, hash); err != nil {
		http.Error(w, "failed to persist trust choice", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// handleRounds returns the per-round timeline for files-mode sessions. In
// git/range mode it returns 200 with an empty rounds list (the wire shape
// stays stable so the frontend doesn't need mode-specific code paths).
//
// GET /api/rounds
func (s *Server) handleRounds(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	session := s.session.Load()
	if session == nil {
		writeJSON(w, map[string]any{"current_round": 0, "rounds": []any{}})
		return
	}

	type roundEntry struct {
		N            int    `json:"n"`
		Additions    int    `json:"additions"`
		Deletions    int    `json:"deletions"`
		CommentCount int    `json:"comment_count"`
		CapturedAt   string `json:"captured_at"`
	}

	// Span current_round + rounds slice under a single RLock so a
	// round-complete that lands between the two reads can't yield an
	// internally inconsistent response (e.g. current=N with rounds ending at N-1).
	session.RLock()
	defer session.RUnlock()

	resp := map[string]any{
		"current_round": session.ReviewRound,
		"rounds":        []roundEntry{},
	}

	if session.Mode != "files" {
		writeJSON(w, resp)
		return
	}

	rounds := session.AvailableRounds()
	if len(rounds) == 0 {
		writeJSON(w, resp)
		return
	}

	// Per-round comment counts (comments where review_round == n).
	counts := make(map[int]int, len(rounds))
	for _, f := range session.Files {
		for _, c := range f.Comments {
			counts[c.ReviewRound]++
		}
	}
	for _, c := range session.ReviewComments() {
		counts[c.ReviewRound]++
	}

	out := make([]roundEntry, 0, len(rounds))
	for _, r := range rounds {
		var capturedAt string
		// Pick the EARLIEST CapturedAt across every file that snapshotted at
		// this round — Go map iteration order is randomized, so picking "the
		// first" produced a non-deterministic captured_at across requests.
		// The earliest is a meaningful representative (the moment the round
		// began capturing) and stable for any given snapshot map.
		var earliest time.Time
		for _, byRound := range session.RoundSnapshots {
			rs, ok := byRound[r]
			if !ok {
				continue
			}
			if earliest.IsZero() || rs.CapturedAt.Before(earliest) {
				earliest = rs.CapturedAt
			}
		}
		if !earliest.IsZero() {
			capturedAt = earliest.Format(time.RFC3339)
		}
		adds, dels := lineStatsForRound(session, r)
		out = append(out, roundEntry{
			N:            r,
			Additions:    adds,
			Deletions:    dels,
			CommentCount: counts[r],
			CapturedAt:   capturedAt,
		})
	}
	resp["rounds"] = out
	writeJSON(w, resp)
}

// lineStatsForRound aggregates added/removed line counts across every file
// with a snapshot at round n, comparing against round n-1. R1 (or any round
// where no n-1 snapshots exist) returns 0/0. Caller must hold session.mu
// (RLock is sufficient).
func lineStatsForRound(session *Session, n int) (int, int) {
	if n <= 1 {
		return 0, 0
	}
	var adds, dels int
	for _, byRound := range session.RoundSnapshots {
		curr, ok := byRound[n]
		if !ok {
			continue
		}
		prev, hasPrev := byRound[n-1]
		if !hasPrev {
			// New file at round n: every line counts as an addition.
			adds += len(diff.SplitLines(curr.Content))
			continue
		}
		entries := diff.ComputeLineDiff(prev.Content, curr.Content)
		for _, e := range entries {
			switch e.Type {
			case "added":
				adds++
			case "removed":
				dels++
			}
		}
	}
	return adds, dels
}

// handleFile returns file content + metadata for a single file.
// GET /api/file?path=server.go[&round=N]
//
// In files mode, ?round=N returns the snapshot recorded for that round. In
// git/range mode, the round parameter is ignored.
func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "path query parameter required", http.StatusBadRequest)
		return
	}

	if served := serveFileAtRound(w, r, s.session.Load(), path); served {
		return
	}

	snapshot, ok := currentFileSnapshot(s.session.Load(), path)
	if !ok {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	writeJSON(w, snapshot)
}

// serveFileAtRound writes a per-round snapshot response if the request
// includes a valid ?round=N for a files-mode session that has a snapshot for
// (path, round). Returns served=true when it has fully written the response
// (including 400/404). Returns served=false when the caller should fall
// through to the working-tree code path (no round param, git/range mode, or
// no snapshot recorded for this round).
func serveFileAtRound(w http.ResponseWriter, r *http.Request, session *Session, path string) bool {
	round, hasRound, valid := parseRoundParam(w, r)
	if !valid {
		// parseRoundParam wrote 400; signal handled.
		return true
	}
	if !hasRound {
		return false
	}
	if session == nil || session.Mode != "files" {
		return false
	}
	session.RLock()
	rs, ok := session.RoundSnapshotForFile(path, round)
	prev, hasPrev := session.RoundSnapshotForFile(path, round-1)
	session.RUnlock()
	if !ok {
		http.Error(w, "file_not_in_round", http.StatusNotFound)
		return true
	}
	resp := map[string]any{
		"path":     path,
		"round":    round,
		"content":  rs.Content,
		"status":   rs.Status,
		"position": rs.Position,
	}
	if hasPrev {
		resp["previous_content"] = prev.Content
	}
	writeJSON(w, resp)
	return true
}

// handleFileDiff returns diff hunks for a file.
// For code files: git diff hunks. For markdown files: inter-round LCS diff.
// GET /api/file/diff?path=server.go[&round=N][&w=1]
//
// In files mode, ?round=N returns the diff between round N's snapshot and
// round (N-1)'s snapshot. R1 is the baseline and has no previous content,
// so the response carries empty hunks. In git/range mode, the round
// parameter is ignored.
//
// ?w=1 recomputes the code diff with whitespace ignored (GitHub's ?w=1 parity);
// the markdown round diff always renders raw.
func (s *Server) handleFileDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "path query parameter required", http.StatusBadRequest)
		return
	}

	sess := s.session.Load()
	if served := serveFileDiffAtRound(w, r, sess, path); served {
		return
	}
	comparison := fileComparisonFromRequest(r)
	if !session.ValidCommitSelection(comparison.commit) {
		http.Error(w, "Bad request: commit must be a SHA or a SHA range", http.StatusBadRequest)
		return
	}
	fullDiff, ok := s.fileDiffForComparison(sess, path, comparison)
	if !ok {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	writeJSON(w, fullDiff)
}

// serveFileDiffAtRound writes a per-round diff response when the request
// includes a valid ?round=N for a files-mode session. Returns served=true
// when it has fully written the response (success or 400/404). Returns
// served=false when the caller should fall through to the working-tree code
// path (no round param, or git/range mode).
func serveFileDiffAtRound(w http.ResponseWriter, r *http.Request, session *Session, path string) bool {
	round, hasRound, valid := parseRoundParam(w, r)
	if !valid {
		return true
	}
	if !hasRound {
		return false
	}
	if session == nil || session.Mode != "files" {
		return false
	}
	session.RLock()
	rs, ok := session.RoundSnapshotForFile(path, round)
	prev, hasPrev := session.RoundSnapshotForFile(path, round-1)
	session.RUnlock()
	if !ok {
		http.Error(w, "file_not_in_round", http.StatusNotFound)
		return true
	}

	resp := map[string]any{
		"hunks":            []diff.DiffHunk{},
		"previous_content": prev.Content,
	}
	if hasPrev && prev.Content != rs.Content {
		entries := diff.ComputeLineDiff(prev.Content, rs.Content)
		hunks := diff.DiffEntriesToHunks(entries)
		if hunks == nil {
			hunks = []diff.DiffHunk{}
		}
		resp["hunks"] = hunks
	}
	writeJSON(w, resp)
	return true
}

// handleAllFileComments returns every file's visible comments in one
// response, keyed by path. The page loads diffs lazily on large reviews, and
// fetching comments per file costs one request each, so it reads them all
// here instead.
func (s *Server) handleAllFileComments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	round, hasRound, valid := parseRoundParam(w, r)
	if !valid {
		return
	}
	sess := s.session.Load()
	byPath := sess.GetVisibleComments()
	if hasRound && sess.Mode == "files" {
		for path, comments := range byPath {
			if atRound := session.CommentsAtOrBeforeRound(comments, round); len(atRound) > 0 {
				byPath[path] = atRound
			} else {
				delete(byPath, path)
			}
		}
	}
	writeJSON(w, byPath)
}

// handleFileComments handles GET (list) and POST (create) for file-scoped comments.
// GET/POST /api/file/comments?path=server.go
//
// In files mode, ?round=N filters the GET response via commentsAtOrBeforeRound:
// only comments authored at or before round N (and replies authored at or
// before N) are returned. Note that the Resolved / ResolvedRound fields on
// each returned comment reflect *current* state, not state-at-round-N — the
// frontend uses ResolvedRound to compute round-faithful resolution itself.
// See commentsAtOrBeforeRound for the full Stage 1 vs Stage 2 contract.
func (s *Server) handleFileComments(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "path query parameter required", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case http.MethodGet:
		round, hasRound, valid := parseRoundParam(w, r)
		if !valid {
			return
		}
		sess := s.session.Load()
		comments := sess.GetComments(path)
		if hasRound && sess.Mode == "files" {
			comments = session.CommentsAtOrBeforeRound(comments, round)
		}
		writeCommentsWithSourceTargets(w, sess, comments)

	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 10<<20) // 10MB
		var req struct {
			StartLine int        `json:"start_line"`
			EndLine   int        `json:"end_line"`
			Side      string     `json:"side"`
			Body      string     `json:"body"`
			Quote     string     `json:"quote"`
			Author    string     `json:"author"`
			Scope     string     `json:"scope"`
			DOMAnchor *DOMAnchor `json:"dom_anchor"`
			ContentID string     `json:"content_id"`
			ViewID    string     `json:"view_id"`
			Label     string     `json:"label"`
			Blocking  bool       `json:"blocking"`

			StartNewThread    bool                      `json:"start_new_thread"`
			AdditionalTargets []session.PinTarget       `json:"additional_targets"`
			RelatedThreadIDs  []string                  `json:"related_thread_ids"`
			RecordedSteps     []feedback.RecordedStep   `json:"recorded_steps"`
			StepRecordings    [][]feedback.RecordedStep `json:"step_recordings"`
			PinScreenshot     *session.PinScreenshot    `json:"pin_screenshot"`
			ScreenshotStatus  string                    `json:"screenshot_status"`
			ScreenshotReason  string                    `json:"screenshot_reason"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		if req.Body == "" {
			http.Error(w, "Comment body is required", http.StatusBadRequest)
			return
		}
		if !feedback.ValidLabel(req.Label) {
			http.Error(w, "Unknown comment label", http.StatusBadRequest)
			return
		}
		if len(req.RelatedThreadIDs) > 0 && req.DOMAnchor == nil {
			http.Error(w, "Related threads require a live pin", http.StatusBadRequest)
			return
		}
		if len(req.RecordedSteps) > 0 && (req.DOMAnchor == nil || !feedback.ValidRecordedSteps(req.RecordedSteps)) {
			http.Error(w, "Invalid recorded steps", http.StatusBadRequest)
			return
		}
		if len(req.StepRecordings) > 0 && (req.DOMAnchor == nil || len(req.RecordedSteps) > 0 || !feedback.ValidStepRecordings(req.StepRecordings)) {
			http.Error(w, "Invalid step recordings", http.StatusBadRequest)
			return
		}
		labelled := func(c session.Comment) session.Comment {
			if req.Label == "" && !req.Blocking {
				return c
			}
			if updated, ok := s.session.Load().SetCommentLabel(path, c.ID, req.Label, req.Blocking); ok {
				return updated
			}
			return c
		}

		if len(req.AdditionalTargets) > 0 {
			if err := s.validateAdditionalPinTargets(path, req.DOMAnchor, req.AdditionalTargets); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		if req.DOMAnchor != nil {
			if req.DOMAnchor.Area != nil && !validAreaAnchor(path, req.DOMAnchor) {
				http.Error(w, "Area bounds must fit within the recorded viewport", http.StatusBadRequest)
				return
			}
			if !isValidPinRouteVariant(req.DOMAnchor.RouteVariant) {
				http.Error(w, "Invalid pin route variant", http.StatusBadRequest)
				return
			}
			author := req.Author
			if author == "" {
				author = s.author
			}
			if err := s.validatePinScreenshot(req.PinScreenshot, req.ScreenshotStatus, req.ScreenshotReason); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			sess := s.session.Load()
			shot := session.PinShot{Screenshot: req.PinScreenshot, Status: req.ScreenshotStatus, Reason: req.ScreenshotReason}
			// A labelled pin starts its own thread: a reply cannot carry its label.
			if req.StartNewThread || req.Label != "" || req.Blocking || req.DOMAnchor.Area != nil || len(req.AdditionalTargets) > 0 ||
				len(req.RelatedThreadIDs) > 0 || len(req.RecordedSteps) > 0 || len(req.StepRecordings) > 0 {
				c, ok := sess.StartLivePinThread(path, author, session.Comment{
					Body: req.Body, Label: req.Label, Blocking: req.Blocking,
					DOMAnchor: req.DOMAnchor, AdditionalTargets: req.AdditionalTargets,
					RelatedThreadIDs: req.RelatedThreadIDs, RecordedSteps: req.RecordedSteps, StepRecordings: req.StepRecordings,
					PinScreenshot:    shot.Screenshot,
					ScreenshotStatus: shot.Status, ScreenshotReason: shot.Reason,
				})
				if !ok {
					http.Error(w, "Choose up to eight distinct threads from this review", http.StatusBadRequest)
					return
				}
				sess.Notify(SSEEvent{Type: "comments-changed"})
				writeJSONStatus(w, http.StatusCreated, c)
				return
			}
			c, merged, ok := sess.PlaceLivePin(path, req.Body, author, req.DOMAnchor, shot)
			if !ok {
				http.Error(w, "Live pin rejected", http.StatusBadRequest)
				return
			}
			if merged {
				if req.PinScreenshot != nil {
					s.removeAttachment(req.PinScreenshot.File)
				}
				sess.Notify(SSEEvent{Type: "comments-changed"})
				writeJSON(w, c)
				return
			}
			// Fan out to SSE so other tabs (and the originating tab's review
			// panel) refresh without waiting for the watcher's 1s mtime tick.
			// The watcher's mergeExternalHunkyardJSON path is suppressed for the
			// daemon's own writes (lastHunkyardJSONMtime equals disk mtime after
			// WriteFiles), so cross-tab sync would otherwise stall until an
			// external mutation. Emitting here closes that gap for live pins.
			sess.Notify(SSEEvent{Type: "comments-changed"})
			writeJSONStatus(w, http.StatusCreated, c)
			return
		}

		// Ensure the file is registered in the session. Files that appear after
		// startup (e.g. user creates a new file while reviewing) may be visible in
		// scoped views but not yet in s.Files.
		s.session.Load().EnsureFileEntry(path)

		if req.Scope == "file" {
			c, ok := s.session.Load().AddFileComment(path, req.Body, req.Author, session.CommentContext{ContentID: req.ContentID, ViewID: req.ViewID})
			if !ok {
				if req.ContentID != "" || req.ViewID != "" {
					http.Error(w, "Review changed; reload before commenting", http.StatusConflict)
					return
				}
				http.Error(w, "File not found", http.StatusNotFound)
				return
			}
			writeJSONStatus(w, http.StatusCreated, labelled(c))
			return
		}

		if req.StartLine < 1 || req.EndLine < req.StartLine {
			http.Error(w, "Invalid line range", http.StatusBadRequest)
			return
		}

		c, ok := s.session.Load().AddComment(path, req.StartLine, req.EndLine, normalizeCommentSide(req.Side), req.Body, req.Quote, req.Author, session.CommentContext{ContentID: req.ContentID, ViewID: req.ViewID})
		if !ok {
			if req.ContentID != "" || req.ViewID != "" {
				http.Error(w, "Review changed; reload before commenting", http.StatusConflict)
				return
			}
			http.Error(w, "File not found", http.StatusNotFound)
			return
		}
		writeJSONStatus(w, http.StatusCreated, labelled(c))

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// normalizeCommentSide canonicalizes the wire `side` field to hunkyard's internal
// representation: "" for the new (right) side and "old" for the deletion (left)
// side. Callers may pass GitHub-style "RIGHT"/"LEFT" (e.g. seeded payloads,
// pulled PR comments, third-party scripts); without normalization, those values
// flow into Comment.Side unchanged and cause the frontend's diff renderer to
// miss them when keying by `lineNumber + ':' + side`, falsely flagging fresh
// comments as "outdated" on first load.
func normalizeCommentSide(s string) string {
	switch strings.ToUpper(s) {
	case "LEFT", "OLD":
		return "old"
	case "RIGHT", "NEW", "":
		return ""
	default:
		return s
	}
}

// handleCommentByID handles PUT/DELETE for individual comments and CRUD for replies.
// PUT/DELETE /api/comment/{id}?path=server.go
// POST       /api/comment/{id}/replies?path=server.go
// PUT        /api/comment/{id}/replies/{rid}?path=server.go
// DELETE     /api/comment/{id}/replies/{rid}?path=server.go
// commentRoute holds the parsed components of a comment-by-ID URL path.
type commentRoute struct {
	kind string // "comment", "reply", "resolve", "restore", ...
	id   string // the comment ID
	sub  string // for replies: the reply ID (may be empty for POST)
}

// routeCommentByID parses a URL suffix like "c5", "c5/replies", "c5/replies/r2",
// "c5/resolve" or "c5/replies/r2/restore" and returns the route components.
// Returns false if the suffix is empty.
func routeCommentByID(trimmed string) (commentRoute, bool) {
	if trimmed == "" {
		return commentRoute{}, false
	}
	if parts := strings.SplitN(trimmed, "/replies", 2); len(parts) == 2 {
		sub := strings.TrimPrefix(parts[1], "/")
		if replyID, ok := strings.CutSuffix(sub, "/restore"); ok && replyID != "" {
			return commentRoute{kind: "reply-restore", id: parts[0], sub: replyID}, true
		}
		return commentRoute{kind: "reply", id: parts[0], sub: sub}, true
	}
	for _, action := range []string{"resolve", "restore", "verdict", "targets", "captures", "source"} {
		if id, ok := strings.CutSuffix(trimmed, "/"+action); ok && id != "" {
			return commentRoute{kind: action, id: id}, true
		}
	}
	return commentRoute{kind: "comment", id: trimmed}, true
}

func (s *Server) handleCommentByID(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/comment/")
	route, ok := routeCommentByID(trimmed)
	if !ok {
		http.Error(w, "Comment ID required", http.StatusBadRequest)
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "path query parameter required", http.StatusBadRequest)
		return
	}

	switch route.kind {
	case "reply":
		s.handleReplyRoute(w, r, path, route.id, route.sub)
	case "restore":
		s.handleRestore(w, r, func(sess *Session) (any, bool) { return sess.RestoreComment(route.id) })
	case "reply-restore":
		s.handleRestore(w, r, func(sess *Session) (any, bool) { return sess.RestoreReply(route.id, route.sub) })
	case "resolve":
		s.handleFileCommentResolve(w, r, path, route.id)
	case "verdict":
		s.handleRuleVerdict(w, r, path, route.id)
	case "targets":
		s.handleEditPinTargets(w, r, path, route.id)
	case "captures":
		s.handleRetainPinCapture(w, r, path, route.id)
	case "source":
		s.handlePinSource(w, r, path, route.id)
	case "comment":
		s.handleFileCommentUpdate(w, r, path, route.id)
	}
}

// handleRestore handles POST .../restore, which undoes a delete.
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request, restore func(*Session) (any, bool)) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sess := s.session.Load()
	restored, ok := restore(sess)
	if !ok {
		http.Error(w, "Nothing to restore", http.StatusNotFound)
		return
	}
	sess.Notify(SSEEvent{Type: "comments-changed"})
	writeJSON(w, restored)
}

// handleFileCommentResolve handles PUT /api/comment/{id}/resolve?path=X.
func (s *Server) handleFileCommentResolve(w http.ResponseWriter, r *http.Request, path, commentID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Resolved bool `json:"resolved"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1MB
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	sess := s.session.Load()
	c, ok := sess.SetCommentResolved(path, commentID, req.Resolved)
	if !ok {
		http.Error(w, "Comment not found", http.StatusNotFound)
		return
	}
	// Fan out to SSE so other tabs (and the originating tab's review
	// panel) reflect the resolved-state flip without waiting for the
	// watcher's 1s mtime tick. Insert/reply/delete already broadcast;
	// resolve must too.
	sess.Notify(SSEEvent{Type: "comments-changed"})
	writeJSON(w, c)
}

type fileCommentPatch struct {
	Body      string     `json:"body"`
	DOMAnchor *DOMAnchor `json:"dom_anchor"`
	PinStatus *string    `json:"pin_status"`
	session.PinShot
}

// handleFileCommentPut decodes the PUT patch and applies a body/anchor edit,
// or a live pin's status report. Extracted from handleFileCommentUpdate to
// keep that switch's cyclomatic complexity within budget.
func (s *Server) handleFileCommentPut(w http.ResponseWriter, r *http.Request, path, id string) {
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	var req fileCommentPatch
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	sess := s.session.Load()
	if req.PinStatus != nil {
		s.putPinStatus(w, sess, path, id, *req.PinStatus)
		return
	}
	if req.Body == "" && req.DOMAnchor == nil {
		http.Error(w, "Comment body is required", http.StatusBadRequest)
		return
	}
	newShot := req.Screenshot != nil || req.Status != ""
	if err := s.validatePinPatch(req, newShot); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c, ok, reason := sess.UpdateCommentWithAnchor(path, id, req.Body, req.DOMAnchor)
	if !ok {
		switch reason {
		case "not_found":
			http.Error(w, "Comment not found", http.StatusNotFound)
		case "anchor_on_code_comment":
			http.Error(w, "dom_anchor is only valid on live pins", http.StatusBadRequest)
		case "anchor_conflicts_with_target":
			http.Error(w, "Choose a different element on the first target’s page", http.StatusBadRequest)
		default:
			http.Error(w, "Update failed", http.StatusBadRequest)
		}
		return
	}
	if newShot {
		if old := sess.ReplacePinShot(path, id, req.PinShot); old != nil && old.File != "" {
			s.removeAttachment(old.File)
		}
		c, _, _ = sess.FindCommentByID(id, path)
	}
	if req.DOMAnchor != nil {
		sess.Notify(SSEEvent{Type: "comments-changed"})
	}
	writeJSON(w, c)
}

// putPinStatus records the status the page found for a live pin.
func (s *Server) putPinStatus(w http.ResponseWriter, sess *Session, path, id, status string) {
	if _, _, found := sess.FindCommentByID(id, path); !found {
		http.Error(w, "Comment not found", http.StatusNotFound)
		return
	}
	c, ok := sess.SetPinStatus(path, id, status)
	if !ok {
		http.Error(w, `pin_status must be "current" or "outdated" on a live pin`, http.StatusBadRequest)
		return
	}
	writeJSON(w, c)
}

// handleFileCommentUpdate handles PUT and DELETE on /api/comment/{id}?path=X.
func (s *Server) handleFileCommentUpdate(w http.ResponseWriter, r *http.Request, path, id string) {
	switch r.Method {
	case http.MethodPut:
		s.handleFileCommentPut(w, r, path, id)

	case http.MethodDelete:
		sess := s.session.Load()
		// Replies cascade automatically because they're nested inside the
		// parent Comment struct.
		if !sess.DeleteComment(path, id) {
			http.Error(w, "Comment not found", http.StatusNotFound)
			return
		}
		// Fan out to SSE so other tabs (and the originating tab's review
		// panel) drop the deleted comment without waiting for the watcher's
		// 1s mtime tick. Insert and reply paths already broadcast; delete
		// must too.
		sess.Notify(SSEEvent{Type: "comments-changed"})
		writeJSON(w, map[string]string{"status": "deleted"})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleCommits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var commits []session.CommitInfo
	if r.URL.Query().Get("scope") == "compare" {
		commits = s.session.Load().GetCompareCommits()
	} else {
		commits = s.session.Load().GetCommits()
	}
	writeJSON(w, commits)
}

// handleBranches returns grouped compare targets for the compare-against picker.
func (s *Server) handleBranches(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sess := s.session.Load()
	sess.RLock()
	repoRoot := sess.RepoRoot
	vc := sess.VCS
	sess.RUnlock()
	if vc == nil {
		writeJSON(w, vcs.CompareTargets{})
		return
	}
	targets, err := vcs.CompareTargetsFor(vc, repoRoot)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, targets)
}

// handleBaseBranch changes the diff base branch for the current session.
func (s *Server) handleBaseBranch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var body struct {
		Branch string `json:"branch"`
		Ref    string `json:"ref"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Bad request: invalid JSON", http.StatusBadRequest)
		return
	}
	ref := strings.TrimSpace(body.Ref)
	if ref == "" {
		ref = strings.TrimSpace(body.Branch)
	}
	if ref == "" {
		http.Error(w, "Bad request: ref is required", http.StatusBadRequest)
		return
	}
	if err := s.session.Load().ChangeBaseBranch(ref); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"ok": "true"})
}

// replyOps abstracts the difference between file-scoped and review-scoped reply operations.
type replyOps struct {
	add    func(body, author string) (Reply, bool)
	update func(replyID, body string) (Reply, bool)
	delete func(replyID string) bool
}

// handleReplyCRUD handles POST/PUT/DELETE for reply routes using the provided
// operations. A reply without an author gets the configured one, as a pin does.
func (s *Server) handleReplyCRUD(w http.ResponseWriter, r *http.Request, replyID string, ops replyOps) {
	switch {
	case r.Method == http.MethodPost && replyID == "":
		r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
		var req struct {
			Body   string `json:"body"`
			Author string `json:"author"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		if req.Body == "" {
			http.Error(w, "Reply body is required", http.StatusBadRequest)
			return
		}
		reply, ok := ops.add(req.Body, cmp.Or(req.Author, s.author))
		if !ok {
			http.Error(w, "Comment not found", http.StatusNotFound)
			return
		}
		writeJSONStatus(w, http.StatusCreated, reply)

	case r.Method == http.MethodPut && replyID != "":
		r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
		var req struct {
			Body string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		if req.Body == "" {
			http.Error(w, "Reply body is required", http.StatusBadRequest)
			return
		}
		reply, ok := ops.update(replyID, req.Body)
		if !ok {
			http.Error(w, "Reply not found", http.StatusNotFound)
			return
		}
		writeJSON(w, reply)

	case r.Method == http.MethodDelete && replyID != "":
		if !ops.delete(replyID) {
			http.Error(w, "Reply not found", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleReplyRoute(w http.ResponseWriter, r *http.Request, filePath, commentID, replyID string) {
	sess := s.session.Load()
	// Wrap each op so that successful mutations fan out comments-changed to
	// SSE subscribers. The watcher's mergeExternalHunkyardJSON path is suppressed
	// for the daemon's own writes (lastHunkyardJSONMtime equals disk mtime after
	// WriteFiles), so cross-tab sync would otherwise stall on reply CRUD in
	// live mode until an external mutation arrived.
	notify := func() { sess.Notify(SSEEvent{Type: "comments-changed"}) }
	addReply := sess.AddReply
	if r.URL.Query().Get("open_pin") == "1" {
		addReply = sess.AddReplyToOpenPin
	}
	s.handleReplyCRUD(w, r, replyID, replyOps{
		add: func(body, author string) (Reply, bool) {
			rep, ok := addReply(filePath, commentID, body, author)
			if ok {
				notify()
			}
			return rep, ok
		},
		update: func(rid, body string) (Reply, bool) {
			rep, ok := sess.UpdateReply(filePath, commentID, rid, body)
			if ok {
				notify()
			}
			return rep, ok
		},
		delete: func(rid string) bool {
			ok := sess.DeleteReply(filePath, commentID, rid)
			if ok {
				notify()
			}
			return ok
		},
	})
}

func (s *Server) handleReviewCommentReplyRoute(w http.ResponseWriter, r *http.Request, commentID, replyID string) {
	s.handleReplyCRUD(w, r, replyID, replyOps{
		add: func(body, author string) (Reply, bool) {
			return s.session.Load().AddReviewCommentReply(commentID, body, author)
		},
		update: func(rid, body string) (Reply, bool) {
			return s.session.Load().UpdateReviewCommentReply(commentID, rid, body)
		},
		delete: func(rid string) bool {
			return s.session.Load().DeleteReviewCommentReply(commentID, rid)
		},
	})
}

func (s *Server) handleReviewComments(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		round, hasRound, valid := parseRoundParam(w, r)
		if !valid {
			return
		}
		comments := s.session.Load().GetReviewComments()
		if hasRound && s.session.Load().Mode == "files" {
			comments = session.CommentsAtOrBeforeRound(comments, round)
		}
		writeJSON(w, comments)

	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
		var req struct {
			Body   string `json:"body"`
			Author string `json:"author"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		if req.Body == "" {
			http.Error(w, "Comment body is required", http.StatusBadRequest)
			return
		}
		c := s.session.Load().AddReviewComment(req.Body, req.Author)
		writeJSONStatus(w, http.StatusCreated, c)

	case http.MethodDelete:
		s.session.Load().ClearAllComments()
		writeJSON(w, map[string]string{"status": "ok"})

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleReviewCommentByID(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/review-comment/")
	route, ok := routeCommentByID(trimmed)
	if !ok {
		http.Error(w, "Comment ID required", http.StatusBadRequest)
		return
	}

	switch route.kind {
	case "reply":
		s.handleReviewCommentReplyRoute(w, r, route.id, route.sub)
	case "restore":
		s.handleRestore(w, r, func(sess *Session) (any, bool) { return sess.RestoreReviewComment(route.id) })
	case "reply-restore":
		s.handleRestore(w, r, func(sess *Session) (any, bool) { return sess.RestoreReviewCommentReply(route.id, route.sub) })
	case "resolve":
		s.handleReviewCommentResolve(w, r, route.id)
	case "comment":
		s.handleReviewCommentUpdate(w, r, route.id)
	default:
		http.NotFound(w, r)
	}
}

// handleReviewCommentResolve handles PUT /api/review-comment/{id}/resolve.
func (s *Server) handleReviewCommentResolve(w http.ResponseWriter, r *http.Request, commentID string) {
	if r.Method != http.MethodPut {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Resolved bool `json:"resolved"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1MB
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	sess := s.session.Load()
	c, ok := sess.ResolveReviewComment(commentID, req.Resolved)
	if !ok {
		http.Error(w, "Comment not found", http.StatusNotFound)
		return
	}
	// Fan out to SSE so other tabs (and the originating tab's review
	// panel) reflect the resolved-state flip without waiting for the
	// watcher's 1s mtime tick. Insert/reply/delete already broadcast;
	// resolve must too.
	sess.Notify(SSEEvent{Type: "comments-changed"})
	writeJSON(w, c)
}

// handleReviewCommentUpdate handles PUT and DELETE on /api/review-comment/{id}.
func (s *Server) handleReviewCommentUpdate(w http.ResponseWriter, r *http.Request, id string) {
	switch r.Method {
	case http.MethodPut:
		r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
		var req struct {
			Body string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}
		if req.Body == "" {
			http.Error(w, "Comment body is required", http.StatusBadRequest)
			return
		}
		c, ok := s.session.Load().UpdateReviewComment(id, req.Body)
		if !ok {
			http.Error(w, "Comment not found", http.StatusNotFound)
			return
		}
		writeJSON(w, c)

	case http.MethodDelete:
		if !s.session.Load().DeleteReviewComment(id) {
			http.Error(w, "Comment not found", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleRoundComplete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sess := s.session.Load()
	sess.RLock()
	isRange := sess.Focus.Kind == FocusRange
	sess.RUnlock()
	if isRange {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "round-complete is not meaningful in range mode",
		})
		return
	}
	if s.owner != nil {
		store, err := s.feedbackStore()
		if err != nil {
			http.Error(w, "cannot open feedback store", http.StatusInternalServerError)
			return
		}
		pending, err := store.Pending()
		if err != nil || len(pending) > 0 {
			http.Error(w, "acknowledge published feedback before starting the next round", http.StatusConflict)
			return
		}
	}
	comments := commentsForTelemetry(sess) // the round just reviewed; signalling clears it
	if err := sess.SignalRoundComplete(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.recordReviewCounting(sess, "round_ready", false, comments)
	writeJSON(w, map[string]string{"status": "ok"})
}

// handleFocus accepts POST /api/focus to switch the session's focus.
// Body is a JSON Focus payload. Rejects full-stack scope without DefaultSHA
// with HTTP 400. SetFocus emits SSE focus-changed on success.
func (s *Server) handleFocus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req Focus
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Bad request: "+err.Error(), http.StatusBadRequest)
		return
	}
	if s.localOnly && (req.Forge != "" || req.ChangeNumber != 0 || req.ForkURL != "" || req.RemoteProject != "" || req.RemoteBaseProject != "" || req.RemoteHost != "" || req.PRURL != "") {
		http.Error(w, "local-only build: remote focus is unavailable", http.StatusForbidden)
		return
	}
	if err := s.session.Load().SetFocus(req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}

//nolint:gocyclo // Owned local publication and legacy compatibility share the finish endpoint.
func (s *Server) handleFinish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.projectPromptsUntrusted() {
		http.Error(w, "project prompt trust required", http.StatusForbidden)
		return
	}

	if s.owner != nil {
		s.handlePublish(w, r)
		return
	}
	sess := s.session.Load()
	// Synchronous, serialized flush before building the agent-facing payload.
	// Bare WriteFiles races with the debounce timer (both call session.AtomicWriteFile
	// concurrently on the same target, which has manifested as ENOENT failures on
	// Windows where the read-after-write window is wider).
	if err := sess.SyncWriteFiles(); err != nil {
		http.Error(w, fmt.Sprintf("writing review file: %v", err), http.StatusInternalServerError)
		return
	}

	newComments := sess.NewCommentCount()
	unresolvedComments := sess.UnresolvedCommentCount()
	stats := s.buildSessionStats(sess)

	approved := unresolvedComments == 0
	comments := []comment.ListedComment{}
	if unresolvedComments > 0 {
		comments = listUnresolvedComments(sess)
	}
	prompt, promptMeta := s.renderFinishPrompts(sess, approved, stats)
	nextCommand := session.NextRoundCommand(sess)
	if !approved {
		sess.SetWaitingForAgent(true)
	}

	// Run the configured command hook (if any) for this finish state. Hooks run
	// synchronously after the review file is persisted so scripts can read
	// $HUNKYARD_REVIEW_PATH; failures/timeouts are logged and never block finish.

	if !s.localOnly {
		s.runFinishHooks(sess, approved, stats)
	}

	// Auto-close-after-approve delay travels with the finish payload so the
	// browser does not need a second /api/config round-trip after approval.
	// That round-trip races with stopDaemonOnApproval, which stops the daemon
	// as soon as the approved finish response has been processed.
	finishResp := map[string]any{
		"status":       "finished",
		"prompt":       prompt,
		"approved":     approved,
		"comments":     comments,
		"next_command": nextCommand,
		"stats":        stats,
		"prompt_meta":  promptMeta,
	}
	if ms, enabled := s.cfg.CloseOnApproveAfterMsEnabled(); enabled {
		finishResp["close_on_approve_after_ms"] = ms
	}
	// The finish event below lets a waiting client stop the daemon at once, so
	// the browser's response must be complete on the wire before it is sent.
	writeJSONComplete(w, finishResp)

	// Encode approved status into SSE event content as JSON so review-cycle
	// clients can extract it without string matching on the prompt.
	// Mirror the finish response so review-cycle consumers see the same fields.
	eventDataMap := map[string]any{
		"prompt":       prompt,
		"approved":     approved,
		"stats":        stats,
		"comments":     comments,
		"next_command": nextCommand,
		"prompt_meta":  promptMeta,
	}
	if ms, enabled := s.cfg.CloseOnApproveAfterMsEnabled(); enabled {
		eventDataMap["close_on_approve_after_ms"] = ms
	}
	eventData, _ := json.Marshal(eventDataMap)
	sess.Notify(SSEEvent{
		Type:    "finish",
		Content: string(eventData),
	})

	if s.status != nil {
		round := sess.GetReviewRound()
		s.status.RoundFinished(round, newComments, unresolvedComments > 0)
		if unresolvedComments > 0 {
			s.status.WaitingForAgent()
		}
	}

	if approved && !s.statsRecorded && !s.sessionStartedAt.IsZero() && !s.cfg.DisableStats {
		session.RecordSessionStats(sess, s.author, s.sessionStartedAt, true)
		s.statsRecorded = true
	}
	s.recordFinish(sess, approved)
}

// buildSessionStats returns duration/files/comments for the current session,
// or nil if the session start time was never recorded.
func (s *Server) buildSessionStats(sess *Session) map[string]any {
	if s.sessionStartedAt.IsZero() {
		return nil
	}
	duration := int(math.Round(time.Since(s.sessionStartedAt).Seconds()))
	files, comments := session.SessionActivity(sess, s.author)
	return map[string]any{
		"duration_seconds":   duration,
		"files_reviewed":     files,
		"comments_submitted": comments,
	}
}

const approvedNoCommentsPrompt = "Review approved with no comments — no changes requested."

func listUnresolvedComments(sess *Session) []comment.ListedComment {
	return listComments(sess, true)
}

func listAllComments(sess *Session) []comment.ListedComment {
	return listComments(sess, false)
}

func listComments(sess *Session, unresolvedOnly bool) []comment.ListedComment {
	cj, err := review.LoadHunkyardJSON(sess.HunkyardJSONPath())
	if err != nil {
		return nil
	}
	return comment.ListCommentsFromHunkyardJSON(cj, unresolvedOnly)
}

func buildCommentsListCommand(sess *Session) string {
	return "hunkyard comments --json " + shellQuoteArg(sess.HunkyardJSONPath())
}

// APIVersion is the HTTP API protocol version returned by GET /api/health as
// api_version. Bump only for breaking changes (removed/renamed fields or
// endpoints, changed field meaning, or changed request shape). Additive
// changes do not require a bump. Clients treat a missing field as version 0.
const APIVersion = 1

// handleShutdown stops the daemon the way SIGTERM does: in-flight responses
// complete and browsers receive server-shutdown. It is readiness-gated because
// an initialising daemon cannot act on the stop until init ends.
func (s *Server) handleShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Any page script, even a same-origin preview, sends Sec-Fetch-Site or
	// Origin; only the CLI may stop the daemon.
	if r.Header.Get("Sec-Fetch-Site") != "" || r.Header.Get("Origin") != "" {
		http.Error(w, "Forbidden: shutdown is CLI-only", http.StatusForbidden)
		return
	}
	// The caller names the daemon it means, so a stale session entry whose
	// port now belongs to another daemon cannot stop that one, even while it
	// is still initialising.
	if pid, err := strconv.Atoi(r.URL.Query().Get("pid")); err != nil || pid != os.Getpid() {
		http.Error(w, "pid does not match this daemon", http.StatusConflict)
		return
	}
	if !s.requireReady(w) {
		return
	}
	if s.stopDaemon == nil {
		http.Error(w, "shutdown not available", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]any{"status": "stopping"})
	s.stopDaemon()
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	browserClients := false
	if sess := s.session.Load(); sess != nil {
		browserClients = sess.HasBrowserClients()
	}
	writeJSON(w, map[string]any{
		"status":          "ok",
		"browser_clients": browserClients,
		"api_version":     APIVersion,
	})
}

// shellQuoteArg quotes a single CLI arg using POSIX single-quote syntax when
// it contains whitespace or shell metacharacters; returns it unchanged
// otherwise. Single quotes inside the arg are escaped as '\”.
func shellQuoteArg(a string) string {
	if a == "" {
		return `''`
	}
	if !strings.ContainsAny(a, " \t\n\"'\\$`*?[]{}();&|<>#~!") {
		return a
	}
	return "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
}

// handleReviewCycle is the unified endpoint for the daemon-client pattern.
// On first call (awaitingFirstReview=true): just blocks until user finishes review.
// On subsequent calls: signals round-complete first, then blocks.
// Returns the same feedback payload as handleFinish.
func (s *Server) handleReviewCycle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sess := s.session.Load()
	// A plan hook starts the next round when the agent submits the plan
	// again. While it waits, the finish prompt says that instead of
	// `hunkyard plan --name`.
	if planHook := planHookParam(r, sess); planHook != "" {
		sess.SetPlanHook(planHook)
		defer sess.SetPlanHook("")
	}

	// Subscribe BEFORE round-complete to avoid missing the finish event
	// if the user clicks "Finish Review" in the brief window between
	// SignalRoundComplete and Subscribe.
	ch := sess.Subscribe()
	defer sess.Unsubscribe(ch)

	if !sess.IsAwaitingFirstReview() {
		// Agent finished changes — signal round-complete so browser refreshes
		if err := sess.SignalRoundComplete(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	for {
		select {
		case event := <-ch:
			if event.Type == "finish" {
				sess.SetAwaitingFirstReview(false)
				// Parse the structured finish event data
				var finishData struct {
					Prompt                string                  `json:"prompt"`
					Approved              bool                    `json:"approved"`
					Stats                 map[string]any          `json:"stats"`
					Comments              []comment.ListedComment `json:"comments"`
					PromptMeta            *prompt.Meta            `json:"prompt_meta"`
					NextCommand           string                  `json:"next_command"`
					CloseOnApproveAfterMs *int                    `json:"close_on_approve_after_ms"`
				}
				json.Unmarshal([]byte(event.Content), &finishData)
				nextCommand := finishData.NextCommand
				if nextCommand == "" {
					nextCommand = session.NextRoundCommand(sess)
				}
				cycleResp := map[string]any{
					"status":       "finished",
					"prompt":       finishData.Prompt,
					"approved":     finishData.Approved,
					"comments":     finishData.Comments,
					"stats":        finishData.Stats,
					"next_command": nextCommand,
					"prompt_meta":  finishData.PromptMeta,
				}
				if finishData.CloseOnApproveAfterMs != nil {
					cycleResp["close_on_approve_after_ms"] = *finishData.CloseOnApproveAfterMs
				}
				writeJSON(w, cycleResp)
				return
			}
			if event.Type == "server-shutdown" {
				// Daemon is shutting down before the user finished reviewing.
				// Tell the client explicitly so it can deny rather than fall
				// through to the connection-error path and silently approve.
				writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{
					"status":   "shutdown",
					"approved": false,
					"comments": []comment.ListedComment{},
					"prompt":   "hunkyard daemon shut down before review was finished.",
				})
				return
			}
		case <-r.Context().Done():
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
	}
}

// planHookParam returns the plan hook kind a review-cycle client declared
// (plan_mode or codex), or "" for any other client or session mode.
func planHookParam(r *http.Request, sess *Session) string {
	if sess.Mode != "plan" {
		return ""
	}
	switch v := r.URL.Query().Get("plan_hook"); v {
	case "plan_mode", "codex":
		return v
	default:
		return ""
	}
}

func (s *Server) handleWaitForEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sess := s.session.Load()
	ch := sess.Subscribe()
	defer sess.Unsubscribe(ch)

	for {
		select {
		case event := <-ch:
			if event.Type == "finish" {
				writeJSON(w, event)
				return
			}
		case <-r.Context().Done():
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher.Flush()

	// Safari won't fire EventSource.onopen until it sees a body byte.
	fmt.Fprint(w, ":\n\n")
	flusher.Flush()

	sess := s.session.Load()
	sess.BrowserConnect()
	defer sess.BrowserDisconnect()

	ch := sess.Subscribe()
	defer sess.Unsubscribe(ch)

	heartbeat := time.NewTicker(sseHeartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ":\n\n")
			flusher.Flush()
		case event, ok := <-ch:
			if !ok {
				return
			}
			data, _ := json.Marshal(event)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.Type, data)
			flusher.Flush()
			// server-shutdown is the last event; returning lets the HTTP
			// server finish shutting down instead of waiting for the client.
			if event.Type == "server-shutdown" {
				return
			}
		}
	}
}

// handleAttachments dispatches both attachment upload (POST /api/attachments)
// and fetch (GET /api/attachments/{filename}). Storage lives at
// review.ReviewPathsFor(s.reviewPath).Attachments so the v4 clearReviewFolder pass
// removes attachments alongside review.json on cleanup.
func (s *Server) handleAttachments(w http.ResponseWriter, r *http.Request) {
	if s.reviewPath == "" {
		http.Error(w, "Attachment storage unavailable (no review path)", http.StatusServiceUnavailable)
		return
	}

	suffix := strings.TrimPrefix(r.URL.Path, "/api/attachments")
	suffix = strings.TrimPrefix(suffix, "/")

	switch r.Method {
	case http.MethodPost:
		if suffix != "" {
			http.Error(w, "POST takes no path suffix", http.StatusBadRequest)
			return
		}
		s.handleAttachmentUpload(w, r)
	case http.MethodGet:
		if suffix == "" {
			http.Error(w, "Filename required", http.StatusBadRequest)
			return
		}
		s.handleAttachmentGet(w, r, suffix)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleAttachmentUpload accepts a single multipart form field named "file"
// containing image bytes. Validates MIME, persists via saveAttachment, and
// returns the *relative* URL (`attachments/<uuid>.<ext>`) the frontend
// should embed verbatim in the comment markdown — the source of truth in
// review.json is the relative form, with each render target rewriting at
// its own publish boundary.
//
// The original_filename is sanitized server-side and returned so the
// frontend can use it as alt text without trusting raw upload metadata.
func (s *Server) handleAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	// Cap the entire request body. Multipart adds a small overhead beyond
	// the raw image bytes; a generous +1MB ceiling keeps the math simple.
	r.Body = http.MaxBytesReader(w, r.Body, MaxAttachmentBytes+(1<<20))

	if err := r.ParseMultipartForm(MaxAttachmentBytes + (1 << 20)); err != nil {
		http.Error(w, "Invalid multipart form: "+err.Error(), http.StatusBadRequest)
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "Missing 'file' field", http.StatusBadRequest)
		return
	}
	defer file.Close()

	// Read up to MaxAttachmentBytes+1 so we can detect overflow distinctly
	// from a successful read at exactly the cap.
	buf := make([]byte, MaxAttachmentBytes+1)
	n, err := io.ReadFull(file, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		http.Error(w, "Read upload: "+err.Error(), http.StatusBadRequest)
		return
	}
	if n > MaxAttachmentBytes {
		http.Error(w, fmt.Sprintf("Image too large (max %d bytes)", MaxAttachmentBytes), http.StatusRequestEntityTooLarge)
		return
	}
	data := buf[:n]

	filename, err := session.SaveAttachment(s.reviewPath, data)
	if err != nil {
		// MIME rejections deserve 415; everything else is 400.
		if strings.HasPrefix(err.Error(), "unsupported image type") {
			http.Error(w, err.Error(), http.StatusUnsupportedMediaType)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// header may be nil if FormFile is called creatively in tests; guard.
	originalFilename := ""
	if header != nil {
		originalFilename = session.SanitizeAttachmentAltText(header.Filename)
	}

	writeJSONStatus(w, http.StatusCreated, map[string]string{
		"filename":          filename,
		"original_filename": originalFilename,
		"url":               "attachments/" + filename,
	})
}

// handleAttachmentGet serves a previously uploaded attachment by its UUID
// filename. The filename regex makes path traversal impossible without the
// caller having to look at r.URL.Path themselves.
func (s *Server) handleAttachmentGet(w http.ResponseWriter, r *http.Request, filename string) {
	// Pin screenshots show the reviewed app; no other site, not even a
	// sibling port on localhost, may read them.
	if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
		http.Error(w, "Attachments are not served to other sites", http.StatusForbidden)
		return
	}
	path, mime, err := session.AttachmentPathFor(s.reviewPath, filename)
	if err != nil {
		http.Error(w, "Invalid attachment filename", http.StatusBadRequest)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "Attachment not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, "Stat failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, filename, info.ModTime(), f)
}

func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	reqPath := strings.TrimPrefix(r.URL.Path, "/files/")
	reqPath = filepath.ToSlash(filepath.Clean(reqPath))
	if reqPath == "" || reqPath == "." || strings.HasPrefix(reqPath, "../") || strings.Contains(reqPath, "/../") {
		http.Error(w, "Invalid file path", http.StatusBadRequest)
		return
	}

	baseDir := s.session.Load().RepoRoot
	fullPath := filepath.Join(baseDir, reqPath)
	cleanPath, err := filepath.EvalSymlinks(fullPath)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	resolvedBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		http.Error(w, "Access denied", http.StatusForbidden)
		return
	}
	if !strings.HasPrefix(cleanPath, resolvedBase+string(filepath.Separator)) {
		http.Error(w, "Access denied", http.StatusForbidden)
		return
	}

	// Repository files are shown as images in documents, never run: a
	// sandbox keeps an HTML or SVG file opened directly from acting as the
	// review page.
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, cleanPath)
}

func (s *Server) handleFilesList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sess := s.session.Load()
	var paths []string
	var err error

	// Try VCS first (works in both "git" and "files" mode when inside a repo),
	// fall back to filesystem walk for non-VCS directories.
	if sess.VCS != nil {
		paths, err = sess.VCS.ListRepoFiles(sess.RepoRoot)
	} else {
		err = fmt.Errorf("no VCS")
	}
	if err != nil {
		paths, err = vcs.WalkFiles(sess.RepoRoot)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	paths = config.FilterPathsIgnored(paths, sess.IgnorePatterns)

	query := r.URL.Query().Get("q")
	const maxResults = 10

	var results []string
	if query == "" {
		// No query: return first N paths alphabetically
		sort.Strings(paths)
		if len(paths) > maxResults {
			results = paths[:maxResults]
		} else {
			results = paths
		}
	} else {
		results = fuzzyFilterPaths(paths, query, maxResults)
	}

	if results == nil {
		results = []string{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(results)
}

// fuzzyFilterPaths scores each path against query using fuzzy matching and
// returns the top N results sorted by score (descending).
func fuzzyFilterPaths(paths []string, query string, limit int) []string {
	query = strings.ToLower(query)

	type scored struct {
		path  string
		score float64
	}
	var matches []scored

	for _, p := range paths {
		s := fuzzyScore(query, p)
		if s >= 0 {
			matches = append(matches, scored{p, s})
		}
	}

	sort.Slice(matches, func(i, j int) bool {
		return matches[i].score > matches[j].score
	})

	if len(matches) > limit {
		matches = matches[:limit]
	}

	result := make([]string, len(matches))
	for i, m := range matches {
		result[i] = m.path
	}
	return result
}

// fuzzyScore returns a score >= 0 if all characters in query appear in text
// in order, or -1 if not. Higher scores indicate better matches.
func fuzzyScore(query, text string) float64 {
	textLower := strings.ToLower(text)
	qi := 0
	score := 0.0
	consecutive := 0
	lastMatchPos := -1

	for ti := 0; ti < len(textLower) && qi < len(query); ti++ {
		if textLower[ti] == query[qi] {
			qi++
			if ti == lastMatchPos+1 {
				consecutive++
				score += float64(consecutive) * 2
			} else {
				consecutive = 0
				score += 1
			}
			if ti == 0 || text[ti-1] == '/' || text[ti-1] == '.' || text[ti-1] == '-' || text[ti-1] == '_' {
				score += 5
			}
			lastMatchPos = ti
		}
	}

	if qi < len(query) {
		return -1
	}
	score -= float64(len(text)) * 0.1
	return score
}

// agentRequestBody is the JSON body for POST /api/agent/request.
type agentRequestBody struct {
	CommentID string `json:"comment_id"`
	FilePath  string `json:"file_path"`
}

// agentName extracts the binary name from the agent command string.
func agentName(cmd string) string {
	parts := strings.Fields(cmd)
	if len(parts) == 0 {
		return "agent"
	}
	return filepath.Base(parts[0])
}

// handleAgentRequest dispatches a comment to the configured agent command.
// POST /api/agent/request
func (s *Server) handleAgentRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.agentCmd == "" {
		http.Error(w, "agent_cmd not configured", http.StatusBadRequest)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var body agentRequestBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.CommentID == "" {
		http.Error(w, "Bad request: comment_id required", http.StatusBadRequest)
		return
	}

	sess := s.session.Load()
	comment, filePath, found := sess.FindCommentByID(body.CommentID, body.FilePath)
	if found {
		sess.SetCommentLive(filePath, comment.ID)
	} else {
		comment, found = sess.FindReviewCommentByID(body.CommentID)
		if !found {
			http.Error(w, "Comment not found", http.StatusNotFound)
			return
		}
		filePath = ""
		sess.SetReviewCommentLive(comment.ID)
	}

	prompt := buildAgentPrompt(comment, filePath)

	// Run agent command asynchronously. Tracked via bgWG so the daemon
	// shutdown path can wait for the reply to be posted before WriteFiles
	// persists the final review state.
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		s.runAgentCmd(prompt, comment.ID, filePath)
	}()

	writeJSONStatus(w, http.StatusAccepted, map[string]any{
		"status":     "accepted",
		"comment_id": body.CommentID,
		"file_path":  filePath,
	})
}

// buildAgentPrompt constructs a prompt string from a comment for the agent.
func buildAgentPrompt(c Comment, filePath string) string {
	var b strings.Builder
	if filePath == "" {
		b.WriteString("A reviewer left a general comment on this review")
	} else {
		b.WriteString("A reviewer left a comment on " + filePath)
		if c.StartLine > 0 {
			if c.EndLine > c.StartLine {
				b.WriteString(fmt.Sprintf(" (lines %d-%d)", c.StartLine, c.EndLine))
			} else {
				b.WriteString(fmt.Sprintf(" (line %d)", c.StartLine))
			}
		}
	}
	b.WriteString(":\n\n")
	if c.Quote != "" {
		b.WriteString("Code:\n```\n")
		b.WriteString(c.Quote)
		b.WriteString("\n```\n\n")
	}
	b.WriteString("Comment:\n> ")
	b.WriteString(c.Body)
	b.WriteString("\n\n")
	for _, reply := range c.Replies {
		b.WriteString(fmt.Sprintf("Reply from %s:\n> %s\n\n", reply.Author, reply.Body))
	}
	b.WriteString("Address this comment. If it requires a code change, make the edit.\n\n" +
		"IMPORTANT: Do NOT run `hunkyard comment` or `hunkyard` commands. " +
		"Just print your response to stdout — it will be posted as a reply automatically.\n")
	return b.String()
}

// runAgentCmd executes the configured agent command with the given prompt.
// If agent_cmd contains {prompt}, the placeholder is replaced with the prompt
// as a single argument. Otherwise, the prompt is piped via stdin.
func (s *Server) runAgentCmd(prompt string, commentID string, filePath string) {
	// Parent on the daemon shutdown ctx so SIGINT/SIGTERM kills
	// the agent subprocess instead of orphaning it (the subprocess has its
	// own session id via daemonSysProcAttr). Tests that don't wire a shutdown
	// ctx fall back to context.Background() — same behavior as before.
	ctx, cancel := context.WithTimeout(s.effectiveCtx(), 10*time.Minute)
	defer cancel()

	parts := strings.Fields(s.agentCmd)
	if len(parts) == 0 {
		return
	}
	log.Printf("agent-request %s: running %q", commentID, s.agentCmd)

	// Replace {prompt} placeholder with the actual prompt as a single argument.
	hasPlaceholder := false
	for i, p := range parts {
		if p == "{prompt}" {
			parts[i] = prompt
			hasPlaceholder = true
		}
	}

	cmd := exec.CommandContext(ctx, parts[0], parts[1:]...)
	if !hasPlaceholder {
		cmd.Stdin = strings.NewReader(prompt)
	}
	sess := s.session.Load()
	cmd.Dir = sess.RepoRoot

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		log.Printf("agent-request %s: error: %v\nStderr: %s", commentID, err, stderr.String())
		return
	}

	response := strings.TrimSpace(stdout.String())
	if response == "" {
		log.Printf("agent-request %s: completed (no output)", commentID)
		return
	}

	author := agentName(s.agentCmd)
	log.Printf("agent-request %s: completed, posting reply (%d bytes)\nResponse: %s\nStderr: %s", commentID, len(response), response, stderr.String())
	// Try original path first, then search all files (path may have changed during agent run)
	_, ok := sess.AddReply(filePath, commentID, response, author)
	if !ok {
		if _, actualPath, found := sess.FindCommentByID(commentID, ""); found {
			_, ok = sess.AddReply(actualPath, commentID, response, author)
			if ok {
				filePath = actualPath
			}
		}
	}
	if !ok {
		_, ok = sess.AddReviewCommentReply(commentID, response, author)
	}
	if !ok {
		if filePath == "" {
			log.Printf("agent-request %s: failed to add reply (comment not found as review-level comment)", commentID)
		} else {
			log.Printf("agent-request %s: failed to add reply (comment not found in file %q)", commentID, filePath)
		}
	} else {
		// On shutdown, skip the refresh fan-out: the SSE subscribers are gone
		// and we're about to WriteFiles. The reply is already in the session
		// (added by AddReply above) and will be persisted.
		select {
		case <-s.effectiveCtx().Done():
			return
		default:
		}
		// Re-read content (and file list/diffs in git mode) so next fetch returns updated data
		sess.RefreshFileContent()
		if sess.Mode == "git" {
			sess.RefreshFileList()
			sess.RefreshDiffs()
		}
		sess.Notify(SSEEvent{Type: "comments-changed"})
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("writeJSON: encode error: %v", err)
	}
}

// writeJSONComplete writes v with a Content-Length and flushes it, so the
// response is fully delivered even if the process ends right afterwards.
func writeJSONComplete(w http.ResponseWriter, v any) {
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(v); err != nil {
		log.Printf("writeJSONComplete: encode error: %v", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
	_, _ = w.Write(body.Bytes())
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// writeJSONStatus commits a JSON response with an explicit HTTP status.
// Headers must be set before WriteHeader; writeJSON alone is too late once
// the response has been committed.
func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, v)
}

// handleRefresh brings working-tree changes made outside an agent round into
// the review (the page's Refresh banner) without starting a new round.
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := s.session.Load().RefreshWorkingTree(); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, map[string]string{"status": "refreshed"})
}

// handleActivity records an interaction in a review tab (throttled by the
// page) so the review does not pause while someone is using it. The
// recording itself happens in markRequestActivity.
func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
