package session

import (
	"encoding/json"
	"os"
)

// writtenState is what the daemon last wrote to (or loaded from) review.json:
// the body of every comment and reply by ID, and each comment's resolved flag.
// It is the common ancestor of memory and disk, so a merge can tell which side
// made a change: an ID it lacks is an addition, and an ID only one side still
// has was deleted on the other.
type writtenState struct {
	bodies   map[string]string
	resolved map[string]bool
}

func newWrittenState(cj HunkyardJSON) *writtenState {
	w := &writtenState{bodies: map[string]string{}, resolved: map[string]bool{}}
	add := func(c Comment) {
		w.bodies[c.ID] = c.Body
		w.resolved[c.ID] = c.Resolved
		for _, r := range c.Replies {
			w.bodies[r.ID] = r.Body
		}
	}
	for _, f := range cj.Files {
		for _, c := range f.Comments {
			add(c)
		}
	}
	for _, c := range cj.ReviewComments {
		add(c)
	}
	return w
}

func (w *writtenState) has(id string) bool {
	_, ok := w.bodies[id]
	return ok
}

// editedOnlyInFrom reports a body that changed in from and not in into.
func (w *writtenState) editedOnlyInFrom(id, into, from string) bool {
	was, ok := w.bodies[id]
	return ok && from != was && into == was
}

// mergeChanges brings the changes from made since the written state into the
// comments of the other side: new comments, except the deleted ones, and for
// comments both have, the body, the resolved flag and the replies. What into
// changed itself stays. It reports whether into changed.
func (w *writtenState) mergeChanges(into *[]Comment, from []Comment, deleted map[string]struct{}) bool {
	changed := false
	index := make(map[string]int, len(*into))
	for i, c := range *into {
		index[c.ID] = i
	}
	for _, fc := range from {
		i, inBoth := index[fc.ID]
		if !inBoth {
			_, tombstoned := deleted[fc.ID]
			if !w.has(fc.ID) && !tombstoned {
				*into = append(*into, fc)
				changed = true
			}
			continue
		}
		ic := &(*into)[i]
		if w.editedOnlyInFrom(fc.ID, ic.Body, fc.Body) {
			ic.Body, ic.AuthorKind, ic.UpdatedAt = fc.Body, fc.AuthorKind, fc.UpdatedAt
			changed = true
		}
		if was, ok := w.resolved[fc.ID]; ok && fc.Resolved != was && ic.Resolved == was {
			ic.Resolved, ic.ResolvedRound = fc.Resolved, fc.ResolvedRound
			changed = true
		}
		if w.mergeReplies(ic, fc.Replies) {
			changed = true
		}
	}
	return changed
}

func (w *writtenState) mergeReplies(into *Comment, from []Reply) bool {
	inFrom := make(map[string]Reply, len(from))
	for _, r := range from {
		inFrom[r.ID] = r
	}
	changed := false
	kept := make([]Reply, 0, len(into.Replies)+len(from))
	inInto := make(map[string]struct{}, len(into.Replies))
	for _, r := range into.Replies {
		inInto[r.ID] = struct{}{}
		other, ok := inFrom[r.ID]
		if !ok && w.has(r.ID) {
			changed = true
			continue
		}
		if ok && w.editedOnlyInFrom(r.ID, r.Body, other.Body) {
			r.Body, r.AuthorKind = other.Body, other.AuthorKind
			changed = true
		}
		kept = append(kept, r)
	}
	for _, r := range from {
		if _, ok := inInto[r.ID]; !ok && !w.has(r.ID) {
			kept = append(kept, r)
			changed = true
		}
	}
	if changed {
		into.Replies = kept
	}
	return changed
}

// absorbExternalReviewChanges merges changes another process wrote to
// review.json since the daemon's last write or load into memory, so the
// daemon's next write keeps them. Callers hold the review lock.
func (s *Session) absorbExternalReviewChanges(identity string) {
	reviewPath := ReviewPathsFor(identity).Review
	info, err := os.Stat(reviewPath)
	s.mu.RLock()
	written, lastMtime := s.lastWritten, s.lastHunkyardJSONMtime
	s.mu.RUnlock()
	if err != nil || written == nil || info.ModTime().Equal(lastMtime) {
		return
	}
	data, err := ReadFileShared(reviewPath)
	if err != nil {
		return
	}
	var disk HunkyardJSON
	if json.Unmarshal(data, &disk) != nil {
		return
	}
	s.mu.Lock()
	changed := false
	for _, f := range s.Files {
		if df, ok := disk.Files[f.Path]; ok && written.mergeChanges(&f.Comments, df.Comments, s.deletedCommentIDs[f.Path]) {
			changed = true
		}
	}
	if written.mergeChanges(&s.reviewComments, disk.ReviewComments, nil) {
		changed = true
	}
	s.mu.Unlock()
	if changed {
		s.notify(SSEEvent{Type: "comments-changed"})
	}
}
