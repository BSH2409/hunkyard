//go:build !windows

package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func TestOnlyToolsThatAreOnAnswerACall(t *testing.T) {
	registered := toolHandlers
	t.Cleanup(func() { toolHandlers = registered })
	var ran []string
	handler := func(id string, reply toolhooks.Reply, err error) struct {
		tool   string
		handle toolhooks.Handler
	} {
		return struct {
			tool   string
			handle toolhooks.Handler
		}{id, func(string, toolhooks.Call) (toolhooks.Reply, error) {
			ran = append(ran, id)
			return reply, err
		}}
	}
	home := t.TempDir()
	for _, id := range []string{"broken", "undo", "guard", "after"} {
		if err := tools.Switch(tools.File(home), tools.Claude, id, true); err != nil {
			t.Fatal(err)
		}
	}
	toolHandlers = toolHandlers[:0:0]
	toolHandlers = append(toolHandlers,
		handler("off", toolhooks.Reply{Denied: &toolhooks.Denial{}}, nil),
		handler("broken", toolhooks.Reply{}, errors.New("no git")),
		handler("undo", toolhooks.Reply{Undo: &toolhooks.Undo{ID: "u1", Files: 2}}, nil))
	var stderr bytes.Buffer
	call := toolhooks.Call{Host: tools.Claude, Event: toolhooks.PostToolUse}
	if reply := answerToolCall(home, call, &stderr); reply.Denied != nil || reply.Undo == nil || reply.Undo.ID != "u1" {
		t.Errorf("reply = %+v", reply)
	}
	if !strings.Contains(stderr.String(), "broken: no git") {
		t.Errorf("stderr = %q", stderr.String())
	}
	toolHandlers = append(toolHandlers, handler("guard", toolhooks.Reply{Denied: &toolhooks.Denial{ID: "g1"}}, nil), handler("after", toolhooks.Reply{}, nil))
	if reply := answerToolCall(home, call, &stderr); reply.Denied == nil || reply.Undo != nil {
		t.Errorf("a denied call replied %+v", reply)
	}
	if got := strings.Join(ran, " "); got != "broken undo broken undo guard" {
		t.Errorf("ran %q", got)
	}
	call.Host = tools.Codex
	if reply := answerToolCall(home, call, &stderr); reply != (toolhooks.Reply{}) {
		t.Errorf("a tool that is off in Codex replied %+v", reply)
	}
}
