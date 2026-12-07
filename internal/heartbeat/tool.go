package heartbeat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/smallnest/pigo/internal/agentcore"
)

// Tools are the model-invocable persistent scheduler tools.
func Tools(path string) []agentcore.AgentTool {
	if path == "" {
		path = ConfigPath()
	}
	return []agentcore.AgentTool{
		&addTool{path: path},
		&listTool{path: path},
		&removeTool{path: path},
		&runTool{path: path},
	}
}

type addTool struct{ path string }

func (t *addTool) Name() string { return "heartbeat_add" }
func (t *addTool) ExecutionMode() agentcore.ToolExecutionMode {
	return agentcore.ToolExecutionSequential
}
func (t *addTool) Description() string {
	return "Create a persistent scheduled prompt. It is stored on disk and run by `pigo heartbeat serve` or `pigo --feishu`, including after restart. interval is a duration (30s, 5m, 1h), a 5-field cron expression, or a named schedule such as 24h|daily@09:00."
}
func (t *addTool) Schema() json.RawMessage {
	return json.RawMessage(`{
  "type": "object",
  "properties": {
    "title": {"type": "string"},
    "prompt": {"type": "string"},
    "interval": {"type": "string", "description": "30s, 5m, 1h, cron, or 24h|daily@09:00"},
    "window_start": {"type": "string", "description": "HH:MM inclusive"},
    "window_end": {"type": "string", "description": "HH:MM exclusive"},
    "new_session": {"type": "boolean"},
    "notify": {"type": "boolean", "description": "When pigo --feishu is running, send the result to the latest Feishu chat."}
  },
  "required": ["title", "prompt", "interval"],
  "additionalProperties": false
}`)
}
func (t *addTool) Execute(_ context.Context, _ string, args json.RawMessage, _ agentcore.ToolUpdateFunc) (agentcore.AgentToolResult, error) {
	var body struct {
		Title       string `json:"title"`
		Prompt      string `json:"prompt"`
		Interval    string `json:"interval"`
		WindowStart string `json:"window_start"`
		WindowEnd   string `json:"window_end"`
		NewSession  bool   `json:"new_session"`
		Notify      bool   `json:"notify"`
	}
	if err := json.Unmarshal(args, &body); err != nil {
		return agentcore.AgentToolResult{}, err
	}
	task, err := Add(t.path, Task{
		Title:                  body.Title,
		Prompt:                 body.Prompt,
		Interval:               body.Interval,
		Enabled:                true,
		TimeWindowStart:        body.WindowStart,
		TimeWindowEnd:          body.WindowEnd,
		NewConversationEachRun: body.NewSession,
		Notify:                 body.Notify,
	}, time.Now())
	if err != nil {
		return agentcore.AgentToolResult{}, err
	}
	return textResult(fmt.Sprintf("heartbeat %s scheduled (%s)", task.ID, task.Interval)), nil
}

type listTool struct{ path string }

func (t *listTool) Name() string { return "heartbeat_list" }
func (t *listTool) ExecutionMode() agentcore.ToolExecutionMode {
	return agentcore.ToolExecutionParallel
}
func (t *listTool) Description() string {
	return "List persistent heartbeat tasks with interval, enabled state, last run, and next due hint."
}
func (t *listTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
}
func (t *listTool) Execute(_ context.Context, _ string, _ json.RawMessage, _ agentcore.ToolUpdateFunc) (agentcore.AgentToolResult, error) {
	cfg, err := Load(t.path)
	if err != nil {
		return agentcore.AgentToolResult{}, err
	}
	if len(cfg.Tasks) == 0 {
		return textResult("no heartbeat tasks"), nil
	}
	var b strings.Builder
	now := time.Now()
	for _, task := range cfg.Tasks {
		fmt.Fprintf(&b, "%s\t%s\t%s\tenabled=%t\tdue=%t\tlast=%d\n", task.ID, task.Title, task.Interval, task.Enabled, Due(task, now), task.LastRunAt)
	}
	return textResult(b.String()), nil
}

type removeTool struct{ path string }

func (t *removeTool) Name() string { return "heartbeat_remove" }
func (t *removeTool) ExecutionMode() agentcore.ToolExecutionMode {
	return agentcore.ToolExecutionSequential
}
func (t *removeTool) Description() string { return "Delete a persistent heartbeat task by id." }
func (t *removeTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`)
}
func (t *removeTool) Execute(_ context.Context, _ string, args json.RawMessage, _ agentcore.ToolUpdateFunc) (agentcore.AgentToolResult, error) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(args, &body); err != nil {
		return agentcore.AgentToolResult{}, err
	}
	if err := Remove(t.path, strings.TrimSpace(body.ID)); err != nil {
		return agentcore.AgentToolResult{}, err
	}
	return textResult("removed " + body.ID), nil
}

type runTool struct{ path string }

func (t *runTool) Name() string { return "heartbeat_run" }
func (t *runTool) ExecutionMode() agentcore.ToolExecutionMode {
	return agentcore.ToolExecutionSequential
}
func (t *runTool) Description() string {
	return "Mark a persistent heartbeat task to run on the next scheduler tick (within 30s when pigo heartbeat serve or pigo --feishu is running)."
}
func (t *runTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`)
}
func (t *runTool) Execute(_ context.Context, _ string, args json.RawMessage, _ agentcore.ToolUpdateFunc) (agentcore.AgentToolResult, error) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(args, &body); err != nil {
		return agentcore.AgentToolResult{}, err
	}
	id := strings.TrimSpace(body.ID)
	err := Update(t.path, func(cfg *Config) error {
		for i := range cfg.Tasks {
			if cfg.Tasks[i].ID == id {
				cfg.Tasks[i].ForceRun = true
				cfg.Tasks[i].Enabled = true
				return nil
			}
		}
		return fmt.Errorf("heartbeat task %q not found", id)
	})
	if err != nil {
		return agentcore.AgentToolResult{}, err
	}
	return textResult("queued " + id), nil
}

func textResult(msg string) agentcore.AgentToolResult {
	return agentcore.AgentToolResult{Content: agentcore.ContentList{agentcore.NewTextContent(msg)}}
}
