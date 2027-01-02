// Package statusline draws the status line of Claude Code from what the user set
// in hunkyard tools.
package statusline

import "encoding/json"

type limit struct {
	Used     *float64 `json:"used_percentage"`
	ResetsAt int64    `json:"resets_at"`
}

// Session is what Claude Code sends a status command. It leaves out what it does
// not know: https://code.claude.com/docs/en/statusline
type Session struct {
	ID    string `json:"session_id"`
	Name  string `json:"session_name"`
	Cwd   string `json:"cwd"`
	Model struct {
		Name string `json:"display_name"`
	} `json:"model"`
	Effort struct {
		Level string `json:"level"`
	} `json:"effort"`
	IsFast      bool   `json:"fast_mode"`
	Version     string `json:"version"`
	OutputStyle struct {
		Name string `json:"name"`
	} `json:"output_style"`
	Vim struct {
		Mode string `json:"mode"`
	} `json:"vim"`
	Agent struct {
		Name string `json:"name"`
	} `json:"agent"`
	Workspace struct {
		Dir      string `json:"current_dir"`
		Worktree string `json:"git_worktree"`
		Repo     struct {
			Owner string `json:"owner"`
			Name  string `json:"name"`
		} `json:"repo"`
	} `json:"workspace"`
	PullRequest struct {
		Number int    `json:"number"`
		Review string `json:"review_state"`
		Kind   string `json:"kind"`
	} `json:"pr"`
	Cost struct {
		USD          float64 `json:"total_cost_usd"`
		DurationMS   int64   `json:"total_duration_ms"`
		LinesAdded   int     `json:"total_lines_added"`
		LinesRemoved int     `json:"total_lines_removed"`
	} `json:"cost"`
	Context struct {
		Tokens int      `json:"total_input_tokens"`
		Window int      `json:"context_window_size"`
		Used   *float64 `json:"used_percentage"`
	} `json:"context_window"`
	Limits struct {
		FiveHours limit `json:"five_hour"`
		Week      limit `json:"seven_day"`
		Spend     limit `json:"spend_limit"`
	} `json:"rate_limits"`
	Cache *struct {
		IsWarm    bool     `json:"warm"`
		HitRatio  *float64 `json:"hit_ratio"`
		ExpiresAt *int64   `json:"expires_at"`
	} `json:"prompt_cache"`
}

// ReadSession keeps what it could read: a field that changes its type must not
// empty the line.
func ReadSession(data []byte) Session {
	var session Session
	_ = json.Unmarshal(data, &session)
	if session.Workspace.Dir == "" {
		session.Workspace.Dir = session.Cwd
	}
	return session
}
