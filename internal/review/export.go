package review

func FindReviewFileByCommentID(commentID string, excludePath string) (string, error) {
	return findReviewFileByCommentID(commentID, excludePath)
}

func CJContainsCommentID(cj *HunkyardJSON, id string) bool {
	return cjContainsCommentID(cj, id)
}

func ClearReviewPath(reviewPath string) error {
	return clearReviewFolder(reviewPath)
}
