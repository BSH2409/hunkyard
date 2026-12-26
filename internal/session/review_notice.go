package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/feedback"
)

// OwnedReview is a live review launched by one host session, with its
// published feedback that has not been acknowledged yet.
type OwnedReview struct {
	ReviewID          string
	Pending           int
	LatestBatchID     string
	LatestDisposition string
}

var reviewIsLive = func(reviewID string) bool {
	_, alive := daemon.FindAliveSession(reviewID)
	return alive
}

// AgentIsWorking reports whether the reviewer published on a running review
// and the agent has not started the next round.
func AgentIsWorking(reviewID string) bool {
	entry, err := daemon.ReadSessionFile(reviewID)
	if err != nil {
		return false
	}
	state, err := probeInboxState(context.Background(), entry.ConnURL())
	return err == nil && state.WaitingForAgent
}

// OwnedOpenReviews lists the live reviews a host session owns. Owner records
// whose review folder is gone are skipped with one stat.
func OwnedOpenReviews(stateRoot, hostKind, hostSessionID string) []OwnedReview {
	if hostKind == "" || hostSessionID == "" {
		return nil
	}
	identity := feedback.IdentityForSeed(hostKind + ":" + hostSessionID)
	entries, err := os.ReadDir(filepath.Join(stateRoot, "owners"))
	if err != nil {
		return nil
	}
	var reviews []OwnedReview
	for _, entry := range entries {
		reviewID, isRecord := strings.CutSuffix(entry.Name(), ".json")
		if !isRecord {
			continue
		}
		reviewDir := filepath.Join(stateRoot, "reviews", reviewID)
		if _, err := os.Stat(reviewDir); err != nil {
			continue
		}
		if _, err := feedback.LoadOwner(stateRoot, reviewID, identity); err != nil || !reviewIsLive(reviewID) {
			continue
		}
		review := OwnedReview{ReviewID: reviewID}
		if store, err := feedback.Open(reviewDir); err == nil {
			if pending, err := store.Pending(); err == nil && len(pending) > 0 {
				latest := pending[len(pending)-1]
				review.Pending, review.LatestBatchID, review.LatestDisposition = len(pending), latest.ID, latest.Disposition
			}
		}
		reviews = append(reviews, review)
	}
	return reviews
}

// TouchOwnedReviewActivity writes state ("turn" or "idle") into the activity
// file of every review the host session owns, live or not. Hooks call it on
// each prompt and tool call, so it reads only owner records: no daemon or
// feedback lookups.
func TouchOwnedReviewActivity(stateRoot, hostKind, hostSessionID, state string) {
	if hostKind == "" || hostSessionID == "" {
		return
	}
	entries, err := os.ReadDir(filepath.Join(stateRoot, "owners"))
	if err != nil {
		return
	}
	identity := feedback.IdentityForSeed(hostKind + ":" + hostSessionID)
	for _, entry := range entries {
		reviewID, isRecord := strings.CutSuffix(entry.Name(), ".json")
		if !isRecord {
			continue
		}
		reviewDir := filepath.Join(stateRoot, "reviews", reviewID)
		if _, err := os.Stat(reviewDir); err != nil {
			continue
		}
		if _, err := feedback.LoadOwner(stateRoot, reviewID, identity); err != nil {
			continue
		}
		_ = os.WriteFile(filepath.Join(reviewDir, "activity"), []byte(state+"\n"), 0o600)
	}
}
