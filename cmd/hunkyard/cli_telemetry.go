package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

const telemetryUsage = `Usage: hunkyard telemetry <on|off|status [--json]|summary [--days N]|export [--out FILE] [--days N]>

Opt-in, local-only usage log under ~/.hunkyard/telemetry. It records counts,
durations, versions and hashed IDs; no prompts, code, paths or names. Nothing
is sent anywhere.

  on, off     Switch recording in the global config
  status      Show whether it is on, where that was set, and the stored files
  summary     Print aggregate delivery and pack usage as JSON
  export      Write a tar.gz of the stored files and a summary to share

Summary and export options:
      --out FILE   Export archive path (default ./hunkyard-telemetry-<date>.tar.gz)
      --days N     Only the last N days, today included (default 0 = all)

HUNKYARD_TELEMETRY=1|0 overrides the config.`

func runTelemetry(args []string) {
	clicmd.Exit(telemetryCommand(args, os.Stdout))
}

func telemetryUsageError(format string, a ...any) error {
	return clicmd.ExitError{Code: 2, Err: fmt.Errorf(format+"\n\n%s", append(a, telemetryUsage)...)}
}

func telemetryCommand(args []string, out io.Writer) error {
	if len(args) == 0 {
		return telemetryUsageError("missing subcommand")
	}
	rest := args[1:]
	switch args[0] {
	case "on", "off":
		if len(rest) > 0 {
			return telemetryUsageError("unknown argument %q", rest[0])
		}
		return telemetrySwitch(args[0] == "on", out)
	case "status":
		return telemetryStatus(rest, out)
	case "summary", "export":
		return telemetryOutput(args[0], rest, out)
	}
	return telemetryUsageError("unknown subcommand %q", args[0])
}

func telemetrySwitch(on bool, out io.Writer) error {
	if err := telemetry.SetEnabledInConfig(on); err != nil {
		return err
	}
	state := "off"
	if on {
		state = "on"
	}
	fmt.Fprintf(out, "Telemetry is %s in the global config.\n", state)
	if telemetry.EnvOverride() {
		fmt.Fprintln(out, "Note: HUNKYARD_TELEMETRY is set and currently overrides the config.")
	}
	return nil
}

func telemetryStatus(args []string, out io.Writer) error {
	jsonOutput := false
	for _, a := range args {
		if a != "--json" {
			return telemetryUsageError("unknown argument %q", a)
		}
		jsonOutput = true
	}
	r := telemetry.Status()
	if jsonOutput {
		enc := json.NewEncoder(out)
		return enc.Encode(r)
	}
	state := "off"
	if r.Enabled {
		state = "on"
	}
	fmt.Fprintf(out, "Telemetry is %s (%s).\n", state, r.Source)
	fmt.Fprintf(out, "Folder: %s\n", r.Dir)
	if r.Files == 0 {
		fmt.Fprintln(out, "No files stored.")
		return nil
	}
	fmt.Fprintf(out, "%d files, %s, %s to %s\n", r.Files, fileSize(r.Bytes), r.Oldest, r.Newest)
	return nil
}

func telemetryOutput(command string, args []string, out io.Writer) error {
	path, days, err := telemetryOutputOptions(command, args)
	if err != nil {
		return err
	}
	if command == "summary" {
		summary, err := telemetry.Summarize(days)
		if err != nil {
			return err
		}
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(summary)
	}
	archive, err := telemetry.Export(path, days)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, archive)
	fmt.Fprintln(out, "contains counts, durations, versions and hashed IDs; no prompts, code, paths or names.")
	if !telemetry.Enabled() {
		fmt.Fprintln(out, "Telemetry is off; the files stored earlier were exported.")
	}
	return nil
}

func telemetryOutputOptions(command string, args []string) (string, int, error) {
	var path string
	days := 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		value := func(name string) (string, error) {
			if v, ok := strings.CutPrefix(arg, name+"="); ok {
				return v, nil
			}
			if i+1 >= len(args) {
				return "", telemetryUsageError("%s needs a value", name)
			}
			i++
			return args[i], nil
		}
		switch {
		case command == "export" && (arg == "--out" || strings.HasPrefix(arg, "--out=")):
			v, err := value("--out")
			if err != nil {
				return "", 0, err
			}
			path = v
		case arg == "--days" || strings.HasPrefix(arg, "--days="):
			v, err := value("--days")
			if err != nil {
				return "", 0, err
			}
			n, convErr := strconv.Atoi(v)
			if convErr != nil || n < 0 {
				return "", 0, telemetryUsageError("--days needs a number of days, 0 or more")
			}
			days = n
		default:
			return "", 0, telemetryUsageError("unknown argument %q", arg)
		}
	}
	return path, days, nil
}

func fileSize(bytes int64) string {
	switch {
	case bytes >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(bytes)/1e6)
	case bytes >= 1e3:
		return fmt.Sprintf("%.1f KB", float64(bytes)/1e3)
	}
	return fmt.Sprintf("%d bytes", bytes)
}
