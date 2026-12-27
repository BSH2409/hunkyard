package preferences

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

const decisionMarker = "DECISION:"

type claudeStreamLine struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Event   struct {
		Type  string `json:"type"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	Result          *string `json:"result"`
	IsError         bool    `json:"is_error"`
	EstimatedTokens int     `json:"estimated_tokens"`
}

type codexStreamLine struct {
	Type string `json:"type"`
	Item struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"item"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Message string `json:"message"`
}

type noteFilter struct {
	marker  string
	emit    func(AdviceEvent)
	held    string
	decided bool
}

func (f *noteFilter) write(chunk string) {
	if f.decided {
		return
	}
	text := f.held + chunk
	if i := strings.Index(text, f.marker); i >= 0 {
		f.decided, f.held = true, ""
		f.send(text[:i])
		return
	}
	keep := 0
	for n := min(len(f.marker)-1, len(text)); n > 0; n-- {
		if strings.HasSuffix(text, f.marker[:n]) {
			keep = n
			break
		}
	}
	f.held = text[len(text)-keep:]
	f.send(text[:len(text)-keep])
}

func (f *noteFilter) flush() {
	if !f.decided {
		f.send(f.held)
	}
	f.held = ""
}

func (f *noteFilter) send(text string) {
	if text != "" {
		f.emit(AdviceEvent{Kind: "note", Text: text})
	}
}

func readAdviceStream(host, marker string, stream io.Reader, progress func(AdviceEvent)) (string, error) {
	if progress == nil {
		progress = func(AdviceEvent) {}
	}
	read := readClaudeLine
	if host == "codex" {
		read = readCodexLine
	}
	state := adviceStreamState{progress: progress, notes: noteFilter{marker: marker, emit: progress}}
	reader := bufio.NewReader(stream)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			read(&state, line)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
	}
	state.notes.flush()
	if state.failure != "" {
		return "", errors.New(state.failure)
	}
	if state.result != nil {
		return *state.result, nil
	}
	return state.text.String(), nil
}

type adviceStreamState struct {
	progress       func(AdviceEvent)
	notes          noteFilter
	text           strings.Builder
	result         *string
	thinkingTokens int
	failure        string
}

func readClaudeLine(state *adviceStreamState, data []byte) {
	var line claudeStreamLine
	if json.Unmarshal(data, &line) != nil {
		return
	}
	switch delta := line.Event.Delta; {
	case line.Type == "result" && line.IsError:
		state.failure = "the CLI reported an error"
		if line.Result != nil && strings.TrimSpace(*line.Result) != "" {
			state.failure = strings.TrimSpace(*line.Result)
		}
	case line.Type == "result" && line.Result != nil:
		state.result = line.Result
	case line.Type == "system" && line.Subtype == "thinking_tokens" && line.EstimatedTokens > state.thinkingTokens:
		state.thinkingTokens = line.EstimatedTokens
		state.progress(AdviceEvent{Kind: "thinking", Tokens: state.thinkingTokens})
	case line.Type == "stream_event" && line.Event.Type == "content_block_delta" && delta.Type == "text_delta":
		state.text.WriteString(delta.Text)
		state.notes.write(delta.Text)
	}
}

func readCodexLine(state *adviceStreamState, data []byte) {
	var line codexStreamLine
	if json.Unmarshal(data, &line) != nil {
		return
	}
	switch {
	case line.Type == "turn.failed" || line.Type == "error":
		state.failure = "the CLI reported an error"
		if line.Error != nil && line.Error.Message != "" {
			state.failure = line.Error.Message
		} else if line.Message != "" {
			state.failure = line.Message
		}
	case line.Type != "item.completed" || line.Item.Text == "":
	case line.Item.Type == "agent_message" || line.Item.Type == "reasoning":
		if line.Item.Type == "agent_message" {
			if state.text.Len() > 0 {
				state.text.WriteString("\n\n")
			}
			state.text.WriteString(line.Item.Text)
		}
		notes := noteFilter{marker: state.notes.marker, emit: state.progress}
		notes.write(strings.TrimRight(line.Item.Text, "\n") + "\n")
		notes.flush()
	}
}
