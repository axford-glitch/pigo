package heartbeat

import (
	"context"
	"log"
	"sync"
	"time"
)

// Runner executes one due task and returns the session id and assistant text.
type Runner func(ctx context.Context, task Task) (sessionID, text string, err error)

// Notify delivers a successful run's text, for example back to Feishu.
type Notify func(ctx context.Context, task Task, text string)

// Engine polls the task file and runs due prompts.
type Engine struct {
	Path   string
	Tick   time.Duration
	Now    func() time.Time
	Runner Runner
	Notify Notify

	mu      sync.Mutex
	running map[string]struct{}
	cancel  context.CancelFunc
}

// Start launches the background loop. A second Start is ignored until Stop.
func (e *Engine) Start(ctx context.Context) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	e.cancel = cancel
	tick := e.Tick
	if tick <= 0 {
		tick = 30 * time.Second
	}
	go e.loop(ctx, tick)
}

// Stop ends the background loop.
func (e *Engine) Stop() {
	e.mu.Lock()
	cancel := e.cancel
	e.cancel = nil
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (e *Engine) loop(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.TickOnce(ctx)
		}
	}
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// TickOnce reloads the file and runs every due or force-run task.
func (e *Engine) TickOnce(ctx context.Context) {
	cfg, err := Load(e.Path)
	if err != nil {
		log.Printf("heartbeat: load: %v", err)
		return
	}
	now := e.now()
	for _, task := range cfg.Tasks {
		if !Due(task, now) {
			continue
		}
		e.execute(ctx, task, now)
	}
}

func (e *Engine) execute(ctx context.Context, task Task, now time.Time) {
	if e.Runner == nil {
		return
	}
	if !e.claim(task.ID) {
		return
	}
	defer e.release(task.ID)
	fresh, ok := e.reloadTask(task.ID)
	if !ok || !Due(fresh, now) {
		return
	}
	sessionID, text, err := e.Runner(ctx, fresh)
	if err != nil {
		log.Printf("heartbeat: task %q: %v", fresh.Title, err)
		return
	}
	ranAt := e.now().UnixMilli()
	_ = Update(e.Path, func(cfg *Config) error {
		for i := range cfg.Tasks {
			if cfg.Tasks[i].ID != fresh.ID {
				continue
			}
			cfg.Tasks[i].LastRunAt = ranAt
			cfg.Tasks[i].ForceRun = false
			if sessionID != "" {
				cfg.Tasks[i].SessionID = sessionID
			}
			if cfg.Tasks[i].CreatedAt == 0 {
				cfg.Tasks[i].CreatedAt = ranAt
			}
			cfg.Tasks[i].RunHistory = append(cfg.Tasks[i].RunHistory, Run{At: ranAt, SessionID: sessionID})
			if len(cfg.Tasks[i].RunHistory) > maxRunHistory {
				cfg.Tasks[i].RunHistory = cfg.Tasks[i].RunHistory[len(cfg.Tasks[i].RunHistory)-maxRunHistory:]
			}
			fresh = cfg.Tasks[i]
			return nil
		}
		return nil
	})
	if e.Notify != nil && fresh.Notify && text != "" {
		e.Notify(ctx, fresh, text)
	}
}

func (e *Engine) reloadTask(id string) (Task, bool) {
	cfg, err := Load(e.Path)
	if err != nil {
		return Task{}, false
	}
	for _, t := range cfg.Tasks {
		if t.ID == id {
			return t, true
		}
	}
	return Task{}, false
}

func (e *Engine) claim(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.running == nil {
		e.running = map[string]struct{}{}
	}
	if _, ok := e.running[id]; ok {
		return false
	}
	e.running[id] = struct{}{}
	return true
}

func (e *Engine) release(id string) {
	e.mu.Lock()
	delete(e.running, id)
	e.mu.Unlock()
}
