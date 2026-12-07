// Package heartbeatcmd is `pigo heartbeat`: list, add, remove, run, and serve
// persistent scheduled prompts.
package heartbeatcmd

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/smallnest/pigo/internal/cli/config"
	"github.com/smallnest/pigo/internal/cli/headless"
	"github.com/smallnest/pigo/internal/cli/run"
	"github.com/smallnest/pigo/internal/heartbeat"
)

func parseHeartbeatStream(raw string) (sessionID, text string) {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, `"type"`) {
			continue
		}
		if strings.Contains(line, `"agent_start"`) {
			if i := strings.Index(line, `"sessionId":"`); i >= 0 {
				rest := line[i+len(`"sessionId":"`):]
				if j := strings.Index(rest, `"`); j >= 0 {
					sessionID = rest[:j]
				}
			}
		}
		if strings.Contains(line, `"turn_end"`) && strings.Contains(line, `"text":"`) {
			if i := strings.Index(line, `"text":"`); i >= 0 {
				rest := line[i+len(`"text":"`):]
				if j := strings.Index(rest, `"`); j >= 0 && rest[:j] != "" {
					text = rest[:j]
				}
			}
		}
	}
	return sessionID, strings.TrimSpace(text)
}

// Run executes a heartbeat subcommand.
func Run(args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errOut, "usage: pigo heartbeat list|add|rm|run|serve")
		return 2
	}
	path := heartbeat.ConfigPath()
	switch args[0] {
	case "list":
		return list(path, out, errOut)
	case "add":
		return add(path, args[1:], out, errOut)
	case "rm", "remove":
		if len(args) != 2 {
			fmt.Fprintln(errOut, "usage: pigo heartbeat rm <id>")
			return 2
		}
		if err := heartbeat.Remove(path, args[1]); err != nil {
			fmt.Fprintf(errOut, "pigo: %v\n", err)
			return 1
		}
		fmt.Fprintln(out, "removed", args[1])
		return 0
	case "run":
		if len(args) != 2 {
			fmt.Fprintln(errOut, "usage: pigo heartbeat run <id>")
			return 2
		}
		return runOne(path, args[1], out, errOut)
	case "serve":
		return serve(path, out, errOut)
	default:
		fmt.Fprintf(errOut, "pigo: unknown heartbeat command %q\n", args[0])
		return 2
	}
}

func list(path string, out, errOut io.Writer) int {
	cfg, err := heartbeat.Load(path)
	if err != nil {
		fmt.Fprintf(errOut, "pigo: %v\n", err)
		return 1
	}
	if len(cfg.Tasks) == 0 {
		fmt.Fprintln(out, "no heartbeat tasks")
		return 0
	}
	now := time.Now()
	for _, task := range cfg.Tasks {
		fmt.Fprintf(out, "%s\t%s\t%s\tenabled=%t\tdue=%t\n", task.ID, task.Title, task.Interval, task.Enabled, heartbeat.Due(task, now))
	}
	return 0
}

func add(path string, args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(errOut)
	title := fs.String("title", "", "task label")
	prompt := fs.String("prompt", "", "prompt to run")
	every := fs.String("every", "", "interval: 5m, 1h, cron, or 24h|daily@09:00")
	window := fs.String("window", "", "HH:MM-HH:MM")
	newSession := fs.Bool("new-session", false, "start a fresh pigo session every run")
	notify := fs.Bool("notify", false, "send the result to the latest Feishu chat when pigo --feishu is running")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	start, end := splitWindow(*window)
	task, err := heartbeat.Add(path, heartbeat.Task{
		Title:                  *title,
		Prompt:                 *prompt,
		Interval:               *every,
		Enabled:                true,
		TimeWindowStart:        start,
		TimeWindowEnd:          end,
		NewConversationEachRun: *newSession,
		Notify:                 *notify,
	}, time.Now())
	if err != nil {
		fmt.Fprintf(errOut, "pigo: %v\n", err)
		return 1
	}
	fmt.Fprintf(out, "added %s\n", task.ID)
	return 0
}

func splitWindow(s string) (string, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	parts := strings.SplitN(s, "-", 2)
	if len(parts) != 2 {
		return s, ""
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
}

func runOne(path, id string, out, errOut io.Writer) int {
	if err := heartbeat.Update(path, func(cfg *heartbeat.Config) error {
		for i := range cfg.Tasks {
			if cfg.Tasks[i].ID == id {
				cfg.Tasks[i].ForceRun = true
				cfg.Tasks[i].Enabled = true
				return nil
			}
		}
		return fmt.Errorf("heartbeat task %q not found", id)
	}); err != nil {
		fmt.Fprintf(errOut, "pigo: %v\n", err)
		return 1
	}
	eng := &heartbeat.Engine{Path: path, Runner: defaultRunner(errOut)}
	eng.TickOnce(context.Background())
	fmt.Fprintln(out, "ran", id)
	return 0
}

func serve(path string, out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	eng := &heartbeat.Engine{Path: path, Runner: defaultRunner(errOut)}
	eng.Start(ctx)
	fmt.Fprintf(out, "heartbeat watching %s\n", path)
	<-ctx.Done()
	eng.Stop()
	return 0
}

func defaultRunner(errOut io.Writer) heartbeat.Runner {
	return func(ctx context.Context, task heartbeat.Task) (string, string, error) {
		cfg, err := config.LoadFileConfig(config.FileConfigPath())
		if err != nil {
			return "", "", err
		}
		model := cfg.Model
		if model == "" {
			model = "openrouter/free"
		}
		sessionID := task.SessionID
		if task.NewConversationEachRun {
			sessionID = ""
		}
		prompt := task.Prompt
		if task.WorkspaceRoot != "" {
			prompt = "workspace: " + task.WorkspaceRoot + "\n" + prompt
		}
		env, err := run.SetupEnv(model, cfg.BaseURL, cfg.Protocol, cfg.Provider, cfg.APIKey, false, false, "", nil, true, run.ToolPolicy{})
		if err != nil {
			return "", "", err
		}
		if env.Plugins != nil {
			defer env.Plugins.Close()
		}
		if env.Memory != nil {
			defer env.Memory.Close()
		}
		var stdout, stderr strings.Builder
		mode, err := headless.ParseOutputMode("stream-json")
		if err != nil {
			return "", "", err
		}
		code := headless.Run(ctx, headless.RunParams{
			Mode:     mode,
			Env:      env,
			Prompt:   prompt,
			Model:    model,
			APIKey:   cfg.APIKey,
			ResumeID: sessionID,
		}, &stdout, &stderr)
		if code != 0 {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = fmt.Sprintf("pigo exited %d", code)
			}
			fmt.Fprintln(errOut, msg)
			return "", "", fmt.Errorf("%s", msg)
		}
		sid, text := parseHeartbeatStream(stdout.String())
		return sid, text, nil
	}
}
