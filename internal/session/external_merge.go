package session

import (
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
)

// writtenState holds the comments and replies the daemon last wrote to (or
// loaded from) review.json, by ID. It is the common ancestor of memory and
// disk, so a merge can tell which side made a change: an ID it lacks is an
// addition, and an ID only one side still has was deleted on the other.
type writtenState struct {
	comments map[string]Comment
	replies  map[string]Reply
}

func newWrittenState(cj HunkyardJSON) *writtenState {
	w := &writtenState{comments: map[string]Comment{}, replies: map[string]Reply{}}
	add := func(comments []Comment) {
		for _, c := range deepCopyComments(comments) {
			w.comments[c.ID] = c
			for _, r := range c.Replies {
				w.replies[r.ID] = r
			}
		}
	}
	for _, f := range cj.Files {
		add(f.Comments)
	}
	add(cj.ReviewComments)
	return w
}

// withLoaded returns the state extended by the comments of files it does not
// know yet, for comments that were loaded without the rest of the review.
func (w *writtenState) withLoaded(files map[string]HunkyardJSONFile) *writtenState {
	extended := newWrittenState(HunkyardJSON{Files: files})
	for id, c := range extended.comments {
		if _, known := w.comments[id]; known {
			for _, r := range c.Replies {
				delete(extended.replies, r.ID)
			}
		}
	}
	maps.Copy(extended.comments, w.comments)
	maps.Copy(extended.replies, w.replies)
	return extended
}

// deepCopyComments copies comments as review.json stores them, so later
// changes in memory do not reach the copy through a shared pointer.
func deepCopyComments(comments []Comment) []Comment {
	data, err := json.Marshal(comments)
	if err != nil {
		return nil
	}
	var out []Comment
	if json.Unmarshal(data, &out) != nil {
		return nil
	}
	return out
}

// mergeChanges brings the changes from made since the written state into the
// comments of the other side: new comments, except the deleted ones, and
// changes to the comments both have. It reports whether into changed.
func (w *writtenState) mergeChanges(into *[]Comment, from []Comment, deleted map[string]struct{}) bool {
	changed := false
	index := make(map[string]int, len(*into))
	for i, c := range *into {
		index[c.ID] = i
	}
	for _, c := range from {
		if i, inBoth := index[c.ID]; inBoth {
			changed = w.mergeComment(&(*into)[i], c) || changed
			continue
		}
		_, written := w.comments[c.ID]
		_, tombstoned := deleted[c.ID]
		if !written && !tombstoned {
			*into = append(*into, c)
			changed = true
		}
	}
	return changed
}

// dropDeleted removes the comments that were written before and are gone from
// the review stored now, under any path.
func (w *writtenState) dropDeleted(from *[]Comment, stored *writtenState) bool {
	before := len(*from)
	*from = slices.DeleteFunc(*from, func(c Comment) bool {
		_, wasWritten := w.comments[c.ID]
		_, isStored := stored.comments[c.ID]
		return wasWritten && !isStored
	})
	return len(*from) != before
}

// mergeComment brings the changes from made into the other side's copy of the
// same comment. A field that side changed too keeps its own value.
func (w *writtenState) mergeComment(into *Comment, from Comment) bool {
	replies, changed := w.mergeReplies(into.Replies, from.Replies)
	if was, ok := w.comments[from.ID]; ok {
		changed = takeChangedFields(was, into, from) || changed
	}
	into.Replies = replies
	return changed
}

func (w *writtenState) mergeReplies(into, from []Reply) ([]Reply, bool) {
	inFrom := make(map[string]Reply, len(from))
	for _, r := range from {
		inFrom[r.ID] = r
	}
	changed := false
	merged := make([]Reply, 0, len(into)+len(from))
	inInto := make(map[string]struct{}, len(into))
	for _, r := range into {
		inInto[r.ID] = struct{}{}
		was, written := w.replies[r.ID]
		other, inBoth := inFrom[r.ID]
		if written && !inBoth {
			changed = true
			continue
		}
		if written {
			changed = takeChangedFields(was, &r, other) || changed
		}
		merged = append(merged, r)
	}
	for _, r := range from {
		_, inBoth := inInto[r.ID]
		_, written := w.replies[r.ID]
		if !inBoth && !written {
			merged = append(merged, r)
			changed = true
		}
	}
	if !changed {
		return into, false
	}
	return merged, true
}

// takeChangedFields copies every field that differs from was in from, but not
// in into. Replies are merged one by one instead.
func takeChangedFields[T Comment | Reply](was T, into *T, from T) bool {
	wasFields, intoFields, fromFields := reflect.ValueOf(was), reflect.ValueOf(into).Elem(), reflect.ValueOf(from)
	changed := false
	for i := range wasFields.NumField() {
		if wasFields.Type().Field(i).Name == "Replies" {
			continue
		}
		before := wasFields.Field(i)
		if sameValue(fromFields.Field(i), before) || !sameValue(intoFields.Field(i), before) {
			continue
		}
		intoFields.Field(i).Set(fromFields.Field(i))
		changed = true
	}
	return changed
}

// sameValue compares two fields; review.json does not tell an empty list from
// a missing one.
func sameValue(a, b reflect.Value) bool {
	if a.Kind() == reflect.Slice && a.Len() == 0 && b.Len() == 0 {
		return true
	}
	return reflect.DeepEqual(a.Interface(), b.Interface())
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
	stored := newWrittenState(disk)
	s.mu.Lock()
	changed := written.dropDeleted(&s.reviewComments, stored)
	for _, f := range s.Files {
		changed = written.dropDeleted(&f.Comments, stored) || changed
		changed = written.mergeChanges(&f.Comments, disk.Files[f.Path].Comments, s.deletedCommentIDs[f.Path]) || changed
	}
	changed = written.mergeChanges(&s.reviewComments, disk.ReviewComments, nil) || changed
	s.mu.Unlock()
	if changed {
		s.notify(SSEEvent{Type: "comments-changed"})
	}
}
