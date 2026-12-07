package feishu

import (
	"context"
	"strings"

	"github.com/smallnest/pigo/internal/heartbeat"
)

func (s *Service) runHeartbeat(ctx context.Context, task heartbeat.Task) (string, string, error) {
	_, st := s.snapshot()
	if task.NewConversationEachRun || task.SessionID == "" {
		st.SessionID = ""
	} else {
		st.SessionID = task.SessionID
	}
	prompt := task.Prompt
	if strings.TrimSpace(task.WorkspaceRoot) != "" {
		prompt = "workspace: " + task.WorkspaceRoot + "\n" + prompt
	}
	res, err := runPrompt(ctx, s.hbOpt, prompt, st, s.sendFile)
	if err != nil {
		return "", "", err
	}
	return res.SessionID, strings.TrimSpace(res.Text), nil
}

func (s *Service) notifyHeartbeat(ctx context.Context, task heartbeat.Task, text string) {
	if !task.Notify || strings.TrimSpace(text) == "" || s.sendText == nil {
		return
	}
	s.mu.Lock()
	chat := s.lastChat
	send := s.sendText
	s.mu.Unlock()
	if chat == "" {
		return
	}
	_ = send(ctx, chat, text)
}
