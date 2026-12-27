package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/BSH2409/hunkyard/internal/feedback"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// failureReason describes a refused request: its status and, when the server
// gave one, the message.
func failureReason(response *http.Response) string {
	message, _ := io.ReadAll(io.LimitReader(response.Body, 4<<10))
	reason := fmt.Sprintf("HTTP %d", response.StatusCode)
	if text := strings.TrimSpace(string(message)); text != "" {
		reason += ": " + text
	}
	return reason
}

// runFeedbackClient starts a round, tells the agent openNote, and waits for
// published feedback.
func runFeedbackClient(entry SessionEntry, key, openNote string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	response, err := OwnerRequest(ctx, entry, key, http.MethodPost, "/api/feedback/round", nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	// A reconnect with unpublished handling work returns the queue without advancing a round.
	if response.StatusCode != 200 && response.StatusCode != 409 {
		return fmt.Errorf("cannot begin review round (%s)", failureReason(response))
	}
	if openNote != "" && response.StatusCode == http.StatusOK {
		fmt.Fprintln(os.Stderr, openNote)
	}
	response, err = OwnerRequest(ctx, entry, key, http.MethodGet, "/api/feedback/await?timeout=45s", nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("cannot await published feedback (%s)", failureReason(response))
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	if err != nil {
		return err
	}
	result := feedback.WithNextStep(content, key)
	if !bytes.Equal(result, content) && bytes.HasSuffix(content, []byte("\n")) {
		result = append(result, '\n')
	}
	_, err = os.Stdout.Write(result)
	return err
}

func RegisterSkills(entry SessionEntry, key, path string) error {
	refs, err := feedback.LoadSkillManifest(path)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{"version": 1, "skills": refs})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	response, err := OwnerRequest(ctx, entry, key, http.MethodPost, "/api/feedback/skills", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("host skill registration failed (HTTP %d)", response.StatusCode)
	}
	return nil
}
