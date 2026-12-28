package handoff

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// Limits are in characters.
const (
	requestLimit = 16_000
	messageLimit = 4_000
	laterLimit   = 32_000
	repliesLimit = 16_000

	readSize    = 1 << 20
	longestLine = 64 << 20
)

// messages keeps the newest texts that fit within limit.
type messages struct {
	texts                []string
	limit, size, omitted int
}

func (m *messages) add(text string) {
	text = shortened(text, messageLimit)
	m.texts = append(m.texts, text)
	m.size += utf8.RuneCountInString(text)
	for m.size > m.limit {
		m.size -= utf8.RuneCountInString(m.texts[0])
		m.texts = m.texts[1:]
		m.omitted++
	}
}

func shortened(text string, limit int) string {
	characters := utf8.RuneCountInString(text)
	if characters <= limit {
		return text
	}
	return fmt.Sprintf("%s\n[cut here: %d more characters]", string([]rune(text)[:limit]), characters-limit)
}

// transcript collects one session's messages as its file is read.
type transcript struct {
	request          string
	later, replies   messages
	isRequestMissing bool

	firstFolder, latestFolder string
	// A host can record one message twice in a row; the newest is kept to tell.
	newestPrompt, newestReply string
	hasPromptEvents           bool
	hasReplyEvents            bool
}

func (t *transcript) addPrompt(text string) {
	text = typedText(text)
	if text == "" || text == t.newestPrompt {
		return
	}
	t.newestPrompt, t.newestReply = text, ""
	if t.request == "" {
		t.request = shortened(text, requestLimit)
		return
	}
	t.later.add(text)
}

func (t *transcript) addReply(text string) {
	text = strings.TrimSpace(text)
	if text == "" || text == t.newestReply {
		return
	}
	t.newestPrompt, t.newestReply = "", text
	t.replies.add(text)
}

func (t *transcript) noteFolder(folder string) {
	if folder == "" {
		return
	}
	if t.firstFolder == "" {
		t.firstFolder = folder
	}
	t.latestFolder = folder
}

func readTranscript(host tools.Host, path string) (transcript, error) {
	read := transcript{later: messages{limit: laterLimit}, replies: messages{limit: repliesLimit}}
	file, err := os.Open(path)
	if err != nil {
		return read, err
	}
	defer file.Close()
	readLine := read.addClaudeLine
	if host == tools.Codex {
		readLine = read.addCodexLine
	}
	err = eachLine(file, readSize, longestLine, func(line []byte) bool {
		readLine(line)
		return true
	})
	return read, err
}

// eachLine passes over lines longer than longest and stops when visit returns false.
func eachLine(source io.Reader, bufferSize, longest int, visit func(line []byte) bool) error {
	reader := bufio.NewReaderSize(source, bufferSize)
	var line []byte
	length := 0
	for {
		part, err := reader.ReadSlice('\n')
		length += len(part)
		if length <= longest {
			line = append(line, part...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		isLast := errors.Is(err, io.EOF)
		if err != nil && !isLast {
			return err
		}
		if length > 0 && length <= longest && !visit(bytes.TrimSuffix(line, []byte("\n"))) || isLast {
			return nil
		}
		line, length = line[:0], 0
	}
}

// decode keeps the fields that fit when a host has changed the type of another.
func decode(line []byte, entry any) bool {
	var mismatch *json.UnmarshalTypeError
	err := json.Unmarshal(line, entry)
	return err == nil || errors.As(err, &mismatch)
}

type origin struct {
	Kind string `json:"kind"`
}

// isUser also accepts messages without an origin, which older versions write.
func (o origin) isUser() bool {
	return slices.Contains([]string{"", "human", "composer", "bridge", "slack-ping", "sdk"}, o.Kind)
}

type claudeEntry struct {
	Type             string `json:"type"`
	Cwd              string `json:"cwd"`
	Entrypoint       string `json:"entrypoint"`
	IsMeta           bool   `json:"isMeta"`
	IsSidechain      bool   `json:"isSidechain"`
	IsCompactSummary bool   `json:"isCompactSummary"`
	IsAPIError       bool   `json:"isApiErrorMessage"`
	Origin           origin `json:"origin"`
	Message          struct {
		Content content `json:"content"`
	} `json:"message"`
	// Attachment holds what the user typed while the agent was working.
	Attachment struct {
		Type        string  `json:"type"`
		CommandMode string  `json:"commandMode"`
		Prompt      content `json:"prompt"`
		Origin      origin  `json:"origin"`
	} `json:"attachment"`
}

func (t *transcript) addClaudeLine(line []byte) {
	var entry claudeEntry
	if !decode(line, &entry) || entry.IsSidechain {
		return
	}
	t.noteFolder(entry.Cwd)
	switch {
	case entry.IsCompactSummary:
		t.isRequestMissing = t.isRequestMissing || t.request == ""
	case entry.IsMeta || entry.IsAPIError:
	case entry.Type == "assistant":
		t.addReply(string(entry.Message.Content))
	case entry.Type == "user" && entry.Origin.isUser():
		t.addPrompt(string(entry.Message.Content))
	case entry.Attachment.Type == "queued_command" && entry.Attachment.CommandMode == "prompt" && entry.Attachment.Origin.isUser():
		t.addPrompt(string(entry.Attachment.Prompt))
	}
}

type codexMessage struct {
	Type    string  `json:"type"`
	Role    string  `json:"role"`
	Content content `json:"content"`
}

type codexEntry struct {
	Type    string `json:"type"`
	Payload struct {
		codexMessage
		ID                 string          `json:"id"`
		Cwd                string          `json:"cwd"`
		Source             json.RawMessage `json:"source"`
		Item               codexMessage    `json:"item"`
		Message            string          `json:"message"`
		ReplacementHistory []codexMessage  `json:"replacement_history"`
	} `json:"payload"`
}

// addCodexLine prefers events, which hold a message as it was typed or shown.
// Codex also records what it sends to the model, where its own text looks like
// the user's; that is read only until the first event.
func (t *transcript) addCodexLine(line []byte) {
	var entry codexEntry
	if !decode(line, &entry) {
		return
	}
	payload := entry.Payload
	switch entry.Type {
	case "session_meta", "turn_context":
		t.noteFolder(payload.Cwd)
	case "response_item":
		t.addCodexModelMessage(payload.codexMessage)
	case "compacted":
		if t.request == "" {
			t.isRequestMissing = true
			for _, message := range payload.ReplacementHistory {
				t.addCodexModelMessage(message)
			}
		}
	case "event_msg":
		switch {
		case payload.Type == "user_message":
			t.addPromptEvent(payload.Message)
		case payload.Type == "agent_message":
			t.addReplyEvent(payload.Message)
		case payload.Type == "item_completed" && payload.Item.Type == "UserMessage":
			t.addPromptEvent(string(payload.Item.Content))
		case payload.Type == "item_completed" && payload.Item.Type == "AgentMessage":
			t.addReplyEvent(string(payload.Item.Content))
		}
	}
}

func (t *transcript) addPromptEvent(text string) {
	t.hasPromptEvents = true
	t.addPrompt(text)
}

func (t *transcript) addReplyEvent(text string) {
	t.hasReplyEvents = true
	t.addReply(text)
}

func (t *transcript) addCodexModelMessage(message codexMessage) {
	switch {
	case message.Type != "message":
	case message.Role == "user" && !t.hasPromptEvents:
		t.addPrompt(string(message.Content))
	case message.Role == "assistant" && !t.hasReplyEvents:
		t.addReply(string(message.Content))
	}
}

// content is the text of a message; tool results, images and reasoning are left out.
type content string

func (c *content) UnmarshalJSON(data []byte) error {
	if data[0] == '"' {
		return json.Unmarshal(data, (*string)(c))
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if !decode(data, &blocks) {
		return nil
	}
	var texts []string
	for _, block := range blocks {
		isText := slices.Contains([]string{"text", "input_text", "output_text"}, block.Type)
		if isText && !hostMessage.MatchString(block.Text) {
			texts = append(texts, block.Text)
		}
	}
	*c = content(strings.Join(texts, "\n"))
	return nil
}

var (
	hostMessage = regexp.MustCompile(`^\s*(?:# AGENTS\.md instructions|\[Request interrupted by user|<(?:INSTRUCTIONS|skill|hook_prompt|user_action|user_shell_command|turn_aborted|subagent_notification|codex_internal_context|recommended_plugins|model_switch|teammate-message|agent-message|cross-session-message)[\s>])`)
	// Claude Code puts the message first for commands that prompt the agent, and
	// the name first for its own, such as /model.
	promptCommand = regexp.MustCompile(`(?s)^\s*<command-message>.*?</command-message>\s*<command-name>(.*?)</command-name>(?:\s*<command-args>(.*?)</command-args>)?`)
	// The user chose to send a paste, so it stays; only its marks go.
	pasteMark = regexp.MustCompile(`</?pasted_content(?:\s[^>]*)?>`)
)

// typedText is empty for a message the user did not type.
func typedText(message string) string {
	if command := promptCommand.FindStringSubmatch(message); command != nil {
		return strings.TrimSpace(command[1] + " " + command[2])
	}
	if hostMessage.MatchString(message) {
		return ""
	}
	return preferences.UserAuthoredText(pasteMark.ReplaceAllString(message, ""))
}
