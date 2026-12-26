package main

import (
	"fmt"
	"net"
	"path/filepath"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestBindReviewListenerFallsBackOnlyFromTheDefaultPort(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port

	ln, err := bindReviewListener("127.0.0.1", port, true, false)
	if err != nil {
		t.Fatalf("defaulted port in use: %v, want a free port instead", err)
	}
	if got := ln.Addr().(*net.TCPAddr).Port; got == port {
		t.Fatalf("listener took the busy port %d", got)
	}
	ln.Close()

	if ln, err := bindReviewListener("127.0.0.1", port, false, false); err == nil {
		ln.Close()
		t.Fatal("an explicitly chosen busy port silently moved")
	}
}

func TestBindReviewListenerUsesTheAvailablePorts(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	taken := busy.Addr().(*net.TCPAddr).Port
	first, second := neighbouringFreePorts(t)

	for _, tc := range []struct {
		name      string
		list      string
		port      int
		companion bool
		want      int
	}{
		{"skips a busy port and comments", fmt.Sprintf("# published\n%d # taken\n%d\n", taken, second), 5000, false, second},
		{"prefers the default when listed", fmt.Sprintf("%d\n%d\n", first, second), second, false, second},
		{"companion needs the next port", fmt.Sprintf("%d\n%d\n%d\n", taken, first, second), 5000, true, first},
		{"no listed port is free", fmt.Sprintf("%d\n", taken), 5000, false, 0},
		{"no pair is listed", fmt.Sprintf("%d\n", first), 5000, true, 0},
		{"unreadable entry", "five thousand\n", 5000, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.WriteFile(t, filepath.Join(home, ".hunkyard", "available-ports"), tc.list)
			listener, err := bindReviewListener("127.0.0.1", tc.port, true, tc.companion)
			if tc.want == 0 {
				if err == nil {
					listener.Close()
					t.Fatal("bound a port outside the list")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			if got := listener.Addr().(*net.TCPAddr).Port; got != tc.want {
				t.Fatalf("port = %d, want %d", got, tc.want)
			}
		})
	}
}

func neighbouringFreePorts(t *testing.T) (first, second int) {
	t.Helper()
	for range 50 {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		if port < 65535 && portIsFree("127.0.0.1", port) && portIsFree("127.0.0.1", port+1) {
			return port, port + 1
		}
	}
	t.Skip("no two neighbouring ports are free")
	return 0, 0
}
