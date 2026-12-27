package preferences

import (
	"errors"
	"runtime"
)

// Native Windows lacks generation publication (an atomic rename over the
// `current` link) and transcript handling.
var SupportedPlatform = runtime.GOOS != "windows"

var ErrUnsupportedPlatform = errors.New("learned preferences are not supported on native Windows yet; use WSL")
