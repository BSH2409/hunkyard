package testutil

import (
	"net"
	"strconv"
	"testing"
)

func TestFreePortPairLeavesBothPortsBindable(t *testing.T) {
	for range 20 {
		port := FreePortPair(t)
		if port < pairPortMin || port >= pairPortMax {
			t.Fatalf("port %d outside [%d, %d)", port, pairPortMin, pairPortMax)
		}
		for _, p := range []int{port, port + 1} {
			ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
			if err != nil {
				t.Fatalf("port %d of pair %d not bindable: %v", p, port, err)
			}
			ln.Close()
		}
	}
}

func TestFreePortPairSkipsTakenPorts(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	taken := held.Addr().(*net.TCPAddr).Port
	free := FreePortPair(t)

	for _, tc := range []struct {
		name       string
		candidates []int
		want       int
		wantErr    bool
	}{
		{"free pair", []int{free}, free, false},
		{"port taken", []int{taken, free}, free, false},
		{"successor taken", []int{taken - 1, free}, free, false},
		{"no free pair", []int{taken, taken}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := 0
			got, err := freePortPair(func() int {
				port := tc.candidates[next]
				next++
				return port
			}, len(tc.candidates))
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("freePortPair = %d, %v; want %d, error %t", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
