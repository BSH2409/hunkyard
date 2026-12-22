package server

import (
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/github"
	"github.com/BSH2409/hunkyard/internal/session"
)

type (
	Session         = session.Session
	Config          = config.Config
	Focus           = session.Focus
	Comment         = session.Comment
	Reply           = session.Reply
	FileEntry       = session.FileEntry
	SSEEvent        = session.SSEEvent
	SessionInfo     = session.SessionInfo
	SessionFileInfo = session.SessionFileInfo
	PRInfo          = github.PRInfo
	DOMAnchor       = session.DOMAnchor
	PRListCache     = github.PRListCache
)

const (
	FocusRange = session.FocusRange
)

const MaxAttachmentBytes = session.MaxAttachmentBytes

// StaleIntegration describes an out-of-date agent integration file.
type StaleIntegration struct {
	Agent    string
	Location string
	Hint     string
	Hash     string
}
