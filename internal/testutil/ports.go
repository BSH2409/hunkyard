package testutil

import (
	"fmt"
	"math/rand/v2"
	"net"
	"strconv"
	"testing"
)

// Candidates come from below the ephemeral ranges (Linux 32768+, Windows and
// macOS 49152+). The OS hands out ephemeral ports in sequence on some
// platforms, so the successor of a port it just returned is the likeliest one
// for the next connection or :0 listener anywhere on the machine to take.
const (
	pairPortMin      = 20000
	pairPortMax      = 32000
	pairPortAttempts = 100
)

// FreePortPair returns a loopback port N such that N and N+1 were both free
// when it returned, for a live or preview review, which listens on its review
// port plus one. Both ports are released, so start the daemon right away.
func FreePortPair(t testing.TB) int {
	t.Helper()
	port, err := freePortPair(func() int {
		return pairPortMin + rand.IntN(pairPortMax-pairPortMin)
	}, pairPortAttempts)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// freePortPair binds each candidate and its successor together and returns
// the first candidate for which both binds succeed.
func freePortPair(candidate func() int, attempts int) (int, error) {
	var lastErr error
	for range attempts {
		port := candidate()
		first, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			lastErr = err
			continue
		}
		second, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port+1)))
		if err != nil {
			first.Close()
			lastErr = err
			continue
		}
		second.Close()
		first.Close()
		return port, nil
	}
	return 0, fmt.Errorf("no free port pair after %d attempts: %w", attempts, lastErr)
}
