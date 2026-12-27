package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/strictjson"
)

const checklistUsage = `Usage: hunkyard checklist --session ID --file PATH

Give a running live review an ordered list of screens, states or design
options to check. Each title opens its page and the reviewer marks it
reviewed; the next feedback batch says which were, as "review_checklist".
The file replaces the earlier list; --file - reads stdin and [] clears it.

  [{"id": "declined", "title": "Card declined", "route": "/pay?state=declined",
    "note": "Check the error message and the retry button."}]

route is a path on the reviewed app, with any query and hash; note is optional.`

func runChecklist(args []string) {
	ctx, stop := signal.NotifyContext(context.Background(), daemon.ShutdownSignals()...)
	defer stop()
	clicmd.Exit(checklistCommand(ctx, args, os.Stdout))
}

func checklistUsageError(msg string) error {
	return clicmd.ExitError{Code: 2, Err: fmt.Errorf("%s\n\n%s", msg, checklistUsage)}
}

func checklistCommand(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("checklist", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	key := fs.String("session", "", "")
	file := fs.String("file", "", "")
	if err := fs.Parse(clicmd.ReorderFlagsFirst(args, nil)); err != nil {
		return checklistUsageError(err.Error())
	}
	if fs.NArg() != 0 || !daemon.ValidSessionKey(*key) || *file == "" {
		return checklistUsageError("checklist needs --session ID and --file PATH")
	}
	var input []byte
	var err error
	if *file == "-" {
		input, err = io.ReadAll(io.LimitReader(os.Stdin, maxChecklistInputBytes+1))
	} else {
		var source *os.File
		source, err = os.Open(*file)
		if err == nil {
			defer source.Close()
			input, err = io.ReadAll(io.LimitReader(source, maxChecklistInputBytes+1))
		}
	}
	if err != nil {
		return fmt.Errorf("read checklist: %w", err)
	}
	if len(input) > maxChecklistInputBytes {
		return checklistUsageError("checklist JSON exceeds 128 KiB")
	}
	var items []session.ReviewChecklistItem
	if err := strictjson.Decode(input, &items); err != nil {
		return checklistUsageError("invalid checklist JSON: " + err.Error())
	}
	if err := session.ValidateReviewChecklist(items); err != nil {
		return checklistUsageError(err.Error())
	}
	if err := sendChecklist(ctx, *key, input); err != nil {
		return err
	}
	if len(items) == 0 {
		_, err = fmt.Fprintln(out, "Cleared the review checklist.")
		return err
	}
	_, err = fmt.Fprintf(out, "The reviewer sees %d item(s) to check. What they marked reviewed arrives with the next published review.\n", len(items))
	return err
}

const maxChecklistInputBytes = 128 << 10

func sendChecklist(ctx context.Context, key string, body []byte) error {
	entry, err := liveDaemonOrWaitForResume(ctx, key, false)
	if errors.Is(err, errReviewPaused) {
		return fmt.Errorf("review %s is paused; resume it with: hunkyard --session %s", key, key)
	}
	if err != nil {
		return err
	}
	resp, err := daemon.OwnerRequest(ctx, entry, key, http.MethodPut, "/api/feedback/checklist", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	reply, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("review rejected the checklist: %s %s", resp.Status, strings.TrimSpace(string(reply)))
	}
	return nil
}
