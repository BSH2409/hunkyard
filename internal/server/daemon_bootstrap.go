package server

import (
	"context"
	"time"
)

func (s *Server) ConfigureDaemon(cfg Config, projectDir, homeDir, reviewPath string, startedAt time.Time) {
	s.cfg = cfg
	s.projectDir = projectDir
	s.homeDir = homeDir
	s.reviewPath = reviewPath
	s.sessionStartedAt = startedAt
}

func (s *Server) SetIntegrationWarnings(stale []StaleIntegration, missing []string) {
	s.staleIntegrations = stale
	s.missingIntegrations = missing
}

func (s *Server) PrimePRListCache(ctx context.Context) {
	if s.prList != nil {
		go func() { _, _ = s.prList.GetCtx(ctx) }()
	}
}

func (s *Server) ShouldRecordStatsOnShutdown() bool {
	return !s.statsRecorded && !s.cfg.DisableStats
}

func (s *Server) Author() string {
	return s.author
}

func (s *Server) DisableRemoteFeatures() {
	s.localOnly = true
	s.prList = nil
	s.agentCmd = ""
}
