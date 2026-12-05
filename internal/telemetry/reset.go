package telemetry

// ResetForTest clears the cached switch state and process context so a test in
// another package can change HUNKYARD_TELEMETRY or the config. Tests only.
func ResetForTest() { resetForTest() }
