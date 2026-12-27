//go:build !windows

package session

func isContention(error) bool { return false }
