package session

import (
	"slices"
	"time"
)

// deletedRecord is a comment or reply the reviewer deleted and can restore.
// It lives in memory only, until the round ends or the comments are reset.
type deletedRecord struct {
	filePath  string // empty for a review-level thread
	commentID string // the deleted comment, or the deleted reply's parent
	replyID   string // empty when the record is a comment
	comment   Comment
	reply     Reply
	index     int
	// queuedRemoteDelete is the provider delete this deletion added to the
	// push queue, or a zero ref.
	queuedRemoteDelete RemoteRef
}

// SetOnDeletedCommentForgotten registers what releases a deleted comment's
// resources once it can no longer be restored. It runs without s.mu held.
func (s *Session) SetOnDeletedCommentForgotten(fn func(Comment)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onDeletedCommentForgotten = fn
}

// ForgetDeletedComments makes every deletion so far final. Caller must not
// hold s.mu.
func (s *Session) ForgetDeletedComments() {
	s.mu.Lock()
	forgotten, release := s.deletedRecords, s.onDeletedCommentForgotten
	s.deletedRecords = nil
	s.mu.Unlock()
	if release == nil {
		return
	}
	for _, rec := range forgotten {
		if rec.replyID == "" {
			release(rec.comment)
		}
	}
}

// findDeletedLocked returns the index of the newest matching record, or -1.
func (s *Session) findDeletedLocked(reviewLevel bool, commentID, replyID string) int {
	for i, rec := range slices.Backward(s.deletedRecords) {
		if (rec.filePath == "") == reviewLevel && rec.commentID == commentID && rec.replyID == replyID {
			return i
		}
	}
	return -1
}

func (s *Session) takeDeletedLocked(i int) deletedRecord {
	rec := s.deletedRecords[i]
	s.deletedRecords = slices.Delete(s.deletedRecords, i, i+1)
	if rec.queuedRemoteDelete != (RemoteRef{}) {
		s.pendingRemoteDeletes = slices.DeleteFunc(s.pendingRemoteDeletes, func(ref RemoteRef) bool {
			return ref == rec.queuedRemoteDelete
		})
	}
	return rec
}

// RestoreComment puts a deleted file comment, or live pin, back as it was. It
// follows a rename, and keeps the comment when its file left the review.
func (s *Session) RestoreComment(id string) (Comment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.findDeletedLocked(false, id, "")
	if i < 0 {
		return Comment{}, false
	}
	rec := s.takeDeletedLocked(i)
	for _, tombstones := range s.deletedCommentIDs {
		delete(tombstones, id)
	}
	at := slices.IndexFunc(s.Files, func(f *FileEntry) bool { return f.Path == rec.filePath })
	if at < 0 {
		at = slices.IndexFunc(s.Files, func(f *FileEntry) bool { return f.OldPath == rec.filePath })
	}
	if at < 0 {
		s.appendOrphanedFiles(map[string]HunkyardJSONFile{rec.filePath: {Comments: []Comment{rec.comment}}})
	} else {
		s.Files[at].Comments = insertAt(s.Files[at].Comments, rec.index, rec.comment)
	}
	s.scheduleWrite()
	return cloneCommentsWithReplies([]Comment{rec.comment})[0], true
}

// RestoreReviewComment puts a deleted review-level thread back as it was.
func (s *Session) RestoreReviewComment(id string) (Comment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.findDeletedLocked(true, id, "")
	if i < 0 {
		return Comment{}, false
	}
	rec := s.takeDeletedLocked(i)
	s.reviewComments = insertAt(s.reviewComments, rec.index, rec.comment)
	s.scheduleWrite()
	return cloneCommentsWithReplies([]Comment{rec.comment})[0], true
}

// RestoreReply puts a deleted reply back on its file comment. It fails while
// the comment itself is gone.
func (s *Session) RestoreReply(commentID, replyID string) (Reply, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, at := s.locateFileCommentLocked("", commentID)
	if f == nil {
		return Reply{}, false
	}
	return s.restoreReplyLocked(&f.Comments[at], false, replyID)
}

// RestoreReviewCommentReply puts a deleted reply back on its review-level
// thread. It fails while the thread itself is gone.
func (s *Session) RestoreReviewCommentReply(commentID, replyID string) (Reply, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.reviewComments, func(c Comment) bool { return c.ID == commentID })
	if at < 0 {
		return Reply{}, false
	}
	return s.restoreReplyLocked(&s.reviewComments[at], true, replyID)
}

func (s *Session) restoreReplyLocked(comment *Comment, reviewLevel bool, replyID string) (Reply, bool) {
	i := s.findDeletedLocked(reviewLevel, comment.ID, replyID)
	if i < 0 {
		return Reply{}, false
	}
	rec := s.takeDeletedLocked(i)
	comment.Replies = insertAt(comment.Replies, rec.index, rec.reply)
	comment.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.scheduleWrite()
	return rec.reply, true
}

// insertAt puts v at index, or at the end when the list has become shorter.
func insertAt[T any](list []T, index int, v T) []T {
	return slices.Insert(list, min(index, len(list)), v)
}
