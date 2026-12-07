package heartbeat

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Load reads the task file. A missing file is an empty config.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Config{SchemaVersion: 2, Tasks: []Task{}}, nil
		}
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse heartbeat %s: %w", path, err)
	}
	if cfg.Tasks == nil {
		cfg.Tasks = []Task{}
	}
	if cfg.SchemaVersion == 0 {
		cfg.SchemaVersion = 2
	}
	return cfg, nil
}

// Save writes the task file atomically, mode 0600.
func Save(path string, cfg Config) error {
	if cfg.SchemaVersion == 0 {
		cfg.SchemaVersion = 2
	}
	if cfg.Tasks == nil {
		cfg.Tasks = []Task{}
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// Update reloads the file, applies fn, and writes it back under a lock.
func Update(path string, fn func(*Config) error) error {
	return withLock(path, func() error {
		cfg, err := Load(path)
		if err != nil {
			return err
		}
		if err := fn(&cfg); err != nil {
			return err
		}
		cfg.Revision++
		return Save(path, cfg)
	})
}

// Add validates and appends a task.
func Add(path string, task Task, now time.Time) (Task, error) {
	task, err := normalizeTask(task, now)
	if err != nil {
		return Task{}, err
	}
	err = Update(path, func(cfg *Config) error {
		cfg.Tasks = append(cfg.Tasks, task)
		return nil
	})
	return task, err
}

// Remove deletes a task by id.
func Remove(path, id string) error {
	return Update(path, func(cfg *Config) error {
		next := cfg.Tasks[:0]
		found := false
		for _, t := range cfg.Tasks {
			if t.ID == id {
				found = true
				continue
			}
			next = append(next, t)
		}
		if !found {
			return fmt.Errorf("heartbeat task %q not found", id)
		}
		cfg.Tasks = next
		return nil
	})
}

func withLock(path string, fn func() error) error {
	lock := path + ".lock"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var f *os.File
	var err error
	for i := 0; i < 50; i++ {
		f, err = os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	if f == nil {
		return fmt.Errorf("heartbeat config is busy")
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(lock)
	}()
	return fn()
}
