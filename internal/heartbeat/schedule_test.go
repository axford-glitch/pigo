package heartbeat

import (
	"context"
	"testing"
	"time"
)

func TestDueInterval(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	task := Task{Enabled: true, Interval: "5m", CreatedAt: start.UnixMilli()}
	if Due(task, start.Add(4*time.Minute)) {
		t.Fatal("fired before 5m")
	}
	if !Due(task, start.Add(5*time.Minute)) {
		t.Fatal("did not fire at 5m")
	}
	task.LastRunAt = start.Add(5 * time.Minute).UnixMilli()
	if Due(task, start.Add(9*time.Minute)) {
		t.Fatal("fired again too soon")
	}
}

func TestDueWindow(t *testing.T) {
	start := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	task := Task{Enabled: true, Interval: "1m", CreatedAt: start.Add(-time.Hour).UnixMilli(), TimeWindowStart: "09:00", TimeWindowEnd: "17:00"}
	if Due(task, start) {
		t.Fatal("fired before the window")
	}
	if !Due(task, start.Add(2*time.Hour)) {
		t.Fatal("did not fire inside the window")
	}
}

func TestDueCronOncePerMinute(t *testing.T) {
	now := time.Date(2026, 12, 7, 9, 15, 30, 0, time.UTC)
	task := Task{Enabled: true, Interval: "15 9 * * *"}
	if !Due(task, now) {
		t.Fatal("cron should be due")
	}
	task.LastRunAt = now.UnixMilli()
	if Due(task, now.Add(20*time.Second)) {
		t.Fatal("cron fired twice in the same minute")
	}
}

func TestDueDaily(t *testing.T) {
	created := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	task := Task{Enabled: true, Interval: "24h|daily@09:00", CreatedAt: created.UnixMilli()}
	before := time.Date(2026, 12, 7, 8, 59, 0, 0, time.UTC)
	at := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	if Due(task, before) {
		t.Fatal("daily fired early")
	}
	if !Due(task, at) {
		t.Fatal("daily did not fire at 09:00")
	}
}

func TestEngineRunsAndRecords(t *testing.T) {
	path := t.TempDir() + "/heartbeat-tasks.json"
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	task, err := Add(path, Task{Title: "ping", Prompt: "say hi", Interval: "1m", Enabled: true, Notify: true}, now.Add(-2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	var ran string
	var notified string
	eng := &Engine{
		Path: path,
		Now:  func() time.Time { return now },
		Runner: func(ctx context.Context, task Task) (string, string, error) {
			ran = task.Prompt
			return "sess-1", "hello", nil
		},
		Notify: func(ctx context.Context, task Task, text string) { notified = text },
	}
	eng.TickOnce(context.Background())
	if ran != "say hi" || notified != "hello" {
		t.Fatalf("ran=%q notified=%q", ran, notified)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tasks[0].ID != task.ID || cfg.Tasks[0].LastRunAt == 0 || cfg.Tasks[0].SessionID != "sess-1" || len(cfg.Tasks[0].RunHistory) != 1 {
		t.Fatalf("saved %+v", cfg.Tasks[0])
	}
	eng.TickOnce(context.Background())
	cfg, _ = Load(path)
	if len(cfg.Tasks[0].RunHistory) != 1 {
		t.Fatal("ran again inside the interval")
	}
}
