package session

import "path/filepath"

type ReviewPaths struct {
	Folder      string
	Review      string
	Snapshots   string
	Attachments string
}

func ReviewPathsFor(identity string) ReviewPaths {
	return ReviewPaths{
		Folder:      identity,
		Review:      reviewJSONPath(identity),
		Snapshots:   filepath.Join(identity, "snapshots.json"),
		Attachments: filepath.Join(identity, "attachments"),
	}
}

func reviewJSONPath(identity string) string {
	return filepath.Join(identity, "review.json")
}
