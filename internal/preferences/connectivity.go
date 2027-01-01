package preferences

import (
	"net"
	"regexp"
	"time"
)

// Neither class says anything about the run itself, so the job is tried again
// at the next trigger instead of waiting for its next slot.
const (
	errorOffline   = "offline"
	errorSuspended = "suspended"
)

// The user has to log in, so this one is shown as failed, not as retrying.
const errorAuthFailed = "auth_failed"

const jobRetryDelay = 30 * time.Minute

// OfflineFailure matches what claude and codex print when they cannot reach their
// service or lose the connection to it. A request that timed out is not one: the
// service can be slow for that request every time.
var OfflineFailure = regexp.MustCompile(`(?i)ENOTFOUND|EAI_AGAIN|ENETUNREACH|EHOSTUNREACH|ECONNREFUSED|ECONNRESET|ETIMEDOUT|getaddrinfo|network is unreachable|could not resolve host|connection error|unable to connect|failed to connect|error sending request|dns error|stream disconnected`)

// IsNetworkUp costs no network traffic, so it can run before every automatic job.
var IsNetworkUp = func() bool {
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

// HasSleptSince works because the wall clock moves on during a suspend and the
// monotonic clock does not.
var HasSleptSince = func(start time.Time) bool {
	return time.Now().Round(0).Sub(start.Round(0))-time.Since(start) > time.Minute
}

func machineFailure(failure string, start time.Time) string {
	if (failure == "timeout" || failure == "command_failed") && HasSleptSince(start) {
		return errorSuspended
	}
	return failure
}

func retryableFailure(class string) bool {
	return class == errorOffline || class == errorSuspended
}
