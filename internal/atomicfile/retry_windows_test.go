//go:build windows

package atomicfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestIsTransient(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"not exist", os.ErrNotExist, true},
		{"file not found", windows.Errno(windows.ERROR_FILE_NOT_FOUND), true},
		{"sharing violation", windows.Errno(windows.ERROR_SHARING_VIOLATION), true},
		{"lock violation", windows.Errno(windows.ERROR_LOCK_VIOLATION), true},
		{"access denied", windows.Errno(windows.ERROR_ACCESS_DENIED), true},
		{"syscall sharing violation", syscall.Errno(windows.ERROR_SHARING_VIOLATION), true},
		{"syscall lock violation", syscall.Errno(windows.ERROR_LOCK_VIOLATION), true},
		{"syscall access denied", syscall.Errno(windows.ERROR_ACCESS_DENIED), true},
		{"syscall file not found", syscall.Errno(windows.ERROR_FILE_NOT_FOUND), true},
		{"syscall path not found", syscall.Errno(windows.ERROR_PATH_NOT_FOUND), true},
		{"path error syscall sharing violation", &os.PathError{Op: "open", Path: "review.json", Err: syscall.Errno(windows.ERROR_SHARING_VIOLATION)}, true},
		{"link error syscall access denied", &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.Errno(windows.ERROR_ACCESS_DENIED)}, true},
		{"wrapped path error syscall sharing violation", fmt.Errorf("worker 0 read: %w", &os.PathError{Op: "open", Path: "review.json", Err: syscall.Errno(windows.ERROR_SHARING_VIOLATION)}), true},
		{"wrapped path error path not found", fmt.Errorf("read: %w", &os.PathError{Op: "open", Path: "review.json", Err: syscall.Errno(windows.ERROR_PATH_NOT_FOUND)}), true},
		{"other", errors.New("boom"), false},
		{"other syscall", syscall.Errno(syscall.EINVAL), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransient(tc.err); got != tc.want {
				t.Fatalf("isTransient(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestReplaceWaitsForAReader(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(target, target+"-moved"); err == nil {
		t.Fatal("Windows let an open file be renamed; the retry is no longer needed")
	}
	time.AfterFunc(20*time.Millisecond, func() { reader.Close() })
	if err := Replace(target, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("content = %q, %v", got, err)
	}
}
