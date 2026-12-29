//go:build !windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/undo"
)

func TestParseUndo(t *testing.T) {
	for arguments, isValid := range map[string]bool{
		"": true, "--json": true, "3f2a91bc": true, "3f2a91bc --yes --json": true, "--clear": true,
		"--yes": false, "--clear 3f2a91bc": false, "--clear --json": false, "one two": false, "--other": false,
	} {
		if _, got := parseUndo(strings.Fields(arguments)); got != isValid {
			t.Errorf("hunkyard undo %s is valid: %v, want %v", arguments, got, isValid)
		}
	}
}

// deletedFile records a command that deleted a.txt and returns its entry.
func deletedFile(t *testing.T) (command undoCommand, output *bytes.Buffer, file, id string) {
	t.Helper()
	repository := testutil.InitTestRepo(t)
	file = filepath.Join(repository, "a.txt")
	testutil.WriteFile(t, file, "contents")
	output = &bytes.Buffer{}
	command = undoCommand{home: t.TempDir(), cwd: repository, stdin: strings.NewReader(""), stdout: output, canAsk: true}
	call := toolhooks.Call{Host: tools.Claude, Event: toolhooks.PreToolUse, Session: "s", Cwd: repository, Tool: "Bash", ToolUseID: "1"}
	if _, err := undo.Handle(command.home, call); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	call.Event = toolhooks.PostToolUse
	reply, err := undo.Handle(command.home, call)
	if err != nil || reply.Undo == nil {
		t.Fatalf("reply = %+v, %v", reply, err)
	}
	return command, output, file, reply.Undo.ID
}

func TestUndoAsksBeforeItRestores(t *testing.T) {
	command, output, file, id := deletedFile(t)
	if err := command.run(undoRequest{}); err != nil || !strings.Contains(output.String(), id) || !strings.Contains(output.String(), "Claude Code  1 file changed\n  deleted   a.txt") {
		t.Fatalf("the list is %q, %v", output, err)
	}
	command.stdin = strings.NewReader("n\n")
	if err := command.run(undoRequest{id: id}); err != nil || !strings.Contains(output.String(), "Restore 1 file? [y/N] Nothing was changed.") {
		t.Errorf("after no: %q, %v", output, err)
	}
	command.canAsk = false
	if err := command.run(undoRequest{id: id}); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("without a terminal: %v", err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("restored without a yes")
	}
	command.canAsk, command.stdin = true, strings.NewReader("y\n")
	if err := command.run(undoRequest{id: id}); err != nil || !strings.Contains(output.String(), "1 file restored. To take that back: hunkyard undo ") {
		t.Errorf("after yes: %q, %v", output, err)
	}
	if data, _ := os.ReadFile(file); string(data) != "contents" {
		t.Errorf("a.txt = %q", data)
	}
	output.Reset()
	if err := command.run(undoRequest{}); err != nil || !strings.Contains(output.String(), "undo of "+id) {
		t.Errorf("the list after the undo is %q, %v", output, err)
	}
}

func TestUndoAsJSON(t *testing.T) {
	command, output, file, id := deletedFile(t)
	if err := command.run(undoRequest{id: id, asJSON: true}); err != nil {
		t.Fatal(err)
	}
	var shown undo.Summary
	if err := json.Unmarshal(output.Bytes(), &shown); err != nil || len(shown.Files) != 1 || shown.Files[0] != (undo.File{Path: "a.txt", Change: "deleted"}) {
		t.Errorf("shown %s, %v", output, err)
	}
	testutil.WriteFile(t, file, "mine")
	output.Reset()
	err := command.run(undoRequest{id: id, asJSON: true, isConfirmed: true})
	if !errors.Is(err, clicmd.ErrReported) || output.String() != `{"restored":0,"error":"a.txt changed since","changed_since":["a.txt"]}`+"\n" {
		t.Errorf("a changed file gives %s, %v", output, err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := command.run(undoRequest{id: id, asJSON: true, isConfirmed: true}); err != nil || !strings.HasPrefix(output.String(), `{"restored":1,"undo":"`) {
		t.Errorf("restoring gives %s, %v", output, err)
	}
}

func TestUndoClear(t *testing.T) {
	command, output, _, id := deletedFile(t)
	if err := command.run(undoRequest{clears: true}); err != nil {
		t.Fatal(err)
	}
	if err := command.run(undoRequest{}); err != nil || strings.Contains(output.String(), id) || !strings.Contains(output.String(), "Nothing to undo") {
		t.Errorf("after --clear: %q, %v", output, err)
	}
	if left, _ := filepath.Glob(filepath.Join(command.home, ".hunkyard", "undo", "*")); len(left) > 1 {
		t.Errorf("left %v", left)
	}
}
