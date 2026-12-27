package server

import "time"

// ConfigureDaemon sets fields assigned by cmd/hunkyard during daemon startup.
func (s *Server) ConfigureDaemon(cfg Config, projectDir, homeDir, reviewPath string, startedAt time.Time) {
	s.cfg = cfg
	s.projectDir = projectDir
	s.homeDir = homeDir
	s.reviewPath = reviewPath
	s.sessionStartedAt = startedAt
}

// SetIntegrationWarnings records stale/missing agent integration hints for the UI.
func (s *Server) SetIntegrationWarnings(stale []StaleIntegration, missing []string) {
	s.staleIntegrations = stale
	s.missingIntegrations = missing
}

// ShouldRecordStatsOnShutdown reports whether shutdown should write session stats.
func (s *Server) ShouldRecordStatsOnShutdown() bool {
	return !s.statsRecorded && !s.cfg.DisableStats
}

// Author returns the daemon's configured comment author name.
func (s *Server) Author() string {
	return s.author
}

// DisableRemoteFeatures removes outbound runtime integrations for the local build.
func (s *Server) DisableRemoteFeatures() {
	s.localOnly = true
	s.prList = nil
	s.agentCmd = ""
}
