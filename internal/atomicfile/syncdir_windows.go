//go:build windows

package atomicfile

// SyncDir does nothing: Windows cannot sync a folder.
func SyncDir(string) error { return nil }
