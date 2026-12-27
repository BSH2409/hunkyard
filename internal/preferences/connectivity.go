package preferences

import (
	"net"
	"regexp"
	"time"
)

// Error classes of an automatic run that could not reach the adviser's
// service or was interrupted by the machine sleeping. Neither says
// anything about the run itself, so the job is tried again at the next
// trigger instead of waiting for its next slot.
const (
	errorOffline   = "offline"
	errorSuspended = "suspended"
)

// jobRetryDelay is how long a job whose run went offline or slept waits
// before the next trigger may run it again.
const jobRetryDelay = 30 * time.Minute

// offlineFailure matches what the adviser CLIs print when they cannot
// reach their service.
var offlineFailure = regexp.MustCompile(`(?i)ENOTFOUND|EAI_AGAIN|ENETUNREACH|EHOSTUNREACH|ECONNREFUSED|getaddrinfo|network is unreachable|could not resolve host|connection error|unable to connect|failed to connect|error sending request|dns error`)

// networkUp reports whether an interface other than loopback is up and
// has a routable address. It costs no network traffic, so it can run
// before every automatic job. Tests replace it.
var networkUp = func() bool {
	interfaces, err := net.Interfaces()
	if err != nil {
		return true
	}
	for _, link := range interfaces {
		if link.Flags&net.FlagUp == 0 || link.Flags&net.FlagRunning == 0 || link.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := link.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			if network, ok := address.(*net.IPNet); ok && network.IP.IsGlobalUnicast() {
				return true
			}
		}
	}
	return false
}

// sleptSince reports whether the machine was suspended for more than a
// minute since start: the wall clock moves on during a suspend, the
// monotonic clock does not. Tests replace it.
var sleptSince = func(start time.Time) bool {
	return time.Now().Round(0).Sub(start.Round(0))-time.Since(start) > time.Minute
}

// machineFailure is failure, or suspended when the machine slept during
// a run that timed out or whose CLI failed. A failure with a definite
// cause, such as a login, keeps its class.
func machineFailure(failure string, start time.Time) string {
	if (failure == "timeout" || failure == "command_failed") && sleptSince(start) {
		return errorSuspended
	}
	return failure
}

func retryableFailure(class string) bool {
	return class == errorOffline || class == errorSuspended
}
