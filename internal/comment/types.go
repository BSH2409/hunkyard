package comment

import (
	"github.com/BSH2409/hunkyard/internal/review"
	"github.com/BSH2409/hunkyard/internal/session"
)

type (
	HunkyardJSON = session.HunkyardJSON
	Comment      = session.Comment
	DOMAnchor    = session.DOMAnchor
)

var (
	loadHunkyardJSON = review.LoadHunkyardJSON
)
