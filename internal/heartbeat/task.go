// Package heartbeat runs persistent scheduled prompts, adapted from Reasonix's
// desktop heartbeat engine. Tasks live in a JSON file and survive process
// restarts. A background tick submits each due prompt as its own pigo run.
package heartbeat

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// maxRunHistory caps stored executions per task.
const maxRunHistory = 20

// Task is one scheduled prompt.
type Task struct {
	ID                     string `json:"id"`
	Title                  string `json:"title"`
	Prompt                 string `json:"prompt"`
	Interval               string `json:"interval"`
	Enabled                bool   `json:"enabled"`
	WorkspaceRoot          string `json:"workspaceRoot,omitempty"`
	SessionID              string `json:"sessionId,omitempty"`
	LastRunAt              int64  `json:"lastRunAt,omitempty"`
	NewConversationEachRun bool   `json:"newConversationEachRun,omitempty"`
	RunHistory             []Run  `json:"runHistory,omitempty"`
	CreatedAt              int64  `json:"createdAt,omitempty"`
	TimeWindowStart        string `json:"timeWindowStart,omitempty"`
	TimeWindowEnd          string `json:"timeWindowEnd,omitempty"`
	Notify                 bool   `json:"notify,omitempty"`
	ForceRun               bool   `json:"forceRun,omitempty"`
}

// Run is one successful execution.
type Run struct {
	At        int64  `json:"at"`
	SessionID string `json:"sessionId,omitempty"`
}

// Config is the on-disk document.
type Config struct {
	SchemaVersion int    `json:"schemaVersion,omitempty"`
	Revision      uint64 `json:"revision,omitempty"`
	Tasks         []Task `json:"tasks"`
}

// ConfigPath is $PIGO_HOME/heartbeat-tasks.json, or ~/.pigo/heartbeat-tasks.json.
func ConfigPath() string {
	dir := os.Getenv("PIGO_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "heartbeat-tasks.json"
		}
		dir = filepath.Join(home, ".pigo")
	}
	return filepath.Join(dir, "heartbeat-tasks.json")
}

// NewID returns a short random task id.
func NewID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return hex.EncodeToString([]byte(time.Now().UTC().Format("150405.000")))
	}
	return hex.EncodeToString(b[:])
}

func normalizeTask(t Task, now time.Time) (Task, error) {
	t.Title = strings.TrimSpace(t.Title)
	t.Prompt = strings.TrimSpace(t.Prompt)
	t.Interval = strings.TrimSpace(t.Interval)
	if t.Title == "" {
		return Task{}, errTitle
	}
	if t.Prompt == "" {
		return Task{}, errPrompt
	}
	if t.Interval == "" {
		return Task{}, errInterval
	}
	if !validSchedule(t.Interval) {
		return Task{}, errInterval
	}
	if t.ID == "" {
		t.ID = NewID()
	}
	if t.CreatedAt == 0 {
		t.CreatedAt = now.UnixMilli()
	}
	return t, nil
}

var (
	errTitle    = errStr("title is required")
	errPrompt   = errStr("prompt is required")
	errInterval = errStr("interval must be a duration (30s, 5m, 1h), a 5-field cron, or a schedule like 24h|daily@09:00")
)

type errStr string

func (e errStr) Error() string { return string(e) }
