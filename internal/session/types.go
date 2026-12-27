package session

import "github.com/BSH2409/hunkyard/internal/vcs"

type (
	DiffHunk   = vcs.DiffHunk
	CommitInfo = vcs.CommitInfo
)

type InheritedScope struct {
	HeadSHA      string
	BaseSHA      string
	Forge        string
	ChangeNumber int
	DiffScope    string
}

type RemoteRef struct {
	Forge        string `json:"forge"`
	ChangeNumber int    `json:"change_number,omitempty"`
	CommentID    int64  `json:"comment_id"`
}
