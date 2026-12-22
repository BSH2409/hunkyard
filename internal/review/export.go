package review

// FindReviewFileByCommentID scans review files for a comment ID.
func FindReviewFileByCommentID(commentID string, excludePath string) (string, error) {
	return findReviewFileByCommentID(commentID, excludePath)
}

// CJContainsCommentID reports whether cj contains the given comment ID.
func CJContainsCommentID(cj *HunkyardJSON, id string) bool {
	return cjContainsCommentID(cj, id)
}

// ClearHunkyardJSON removes the review file for the given output directory.
func ClearHunkyardJSON(outputDir string) error {
	return clearHunkyardJSON(outputDir)
}

// ClearReviewPath removes a resolved review identity folder.
func ClearReviewPath(reviewPath string) error {
	return clearReviewFolder(reviewPath)
}
