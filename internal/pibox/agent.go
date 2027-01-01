package pibox

import (
	"context"
	"errors"
)

// AgentConfig supplies initial settings only when creating a named conversation.
type AgentConfig struct {
	Instructions string   `json:"instructions,omitempty"`
	Tools        []string `json:"tools,omitempty"`
	// Model and ThinkingLevel override the provider defaults when nonempty.
	Model string `json:"model,omitempty"`
	// ThinkingLevel is off, minimal, low, medium, high, xhigh, or max.
	ThinkingLevel string `json:"thinkingLevel,omitempty"`
}

// Agent references a conversation in one live Box.
type Agent struct {
	box *Box
	id  uint64
}

// Agent opens or creates a named agent. Go and JS share the same namespace.
func (b *Box) Agent(ctx context.Context, name string, cfg AgentConfig) (*Agent, error) {
	if name == "" {
		return nil, errors.New("agent name is required")
	}
	a := &Agent{box: b}
	err := b.call(ctx, map[string]any{"method": "agent", "config": map[string]any{
		"id": name, "instructions": cfg.Instructions, "tools": cfg.Tools,
		"model": cfg.Model, "thinkingLevel": cfg.ThinkingLevel,
	}}, &a.id)
	if err != nil {
		return nil, err
	}
	return a, nil
}

func (b *Box) call(ctx context.Context, req, out any) error {
	if b.closing.Load() {
		return errors.New("pibox closed")
	}
	return b.engine.Call(ctx, req, out)
}

// ID returns the conversation ID within this session.
func (a *Agent) ID() uint64 { return a.id }

// Ask submits one message and returns the assistant's text. Use Submit for a
// stable request ID or access to the settlement record.
func (a *Agent) Ask(ctx context.Context, content string) (string, error) {
	var text string
	err := a.box.call(ctx, map[string]any{"method": "ask", "id": a.id, "content": content}, &text)
	return text, err
}

// Input identifies an input. Reuse a nonempty RequestID to retry admission
// without adding a duplicate message to this conversation.
type Input struct {
	Content   string
	RequestID string
}

// Submission references a durable admission, not necessarily a reply.
type Submission struct {
	box *Box
	id  uint64
}

// Submit returns once the input is admitted.
func (a *Agent) Submit(ctx context.Context, input Input) (*Submission, error) {
	s := &Submission{box: a.box}
	err := a.box.call(ctx, map[string]any{"method": "submit", "id": a.id, "content": input.Content, "requestId": input.RequestID}, &s.id)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// ID returns the durable submission ID within this session.
func (s *Submission) ID() uint64 { return s.id }

// Settlement reports the terminal status of an input. Answer is an entry ID,
// not the text of the answer. Unanswered inputs include a Reason.
type Settlement struct {
	ID             uint64 `json:"id"`
	ConversationID uint64 `json:"conversationId"`
	RequestID      string `json:"requestId"`
	Status         string `json:"status"`
	Entry          uint64 `json:"entry"`
	Answer         uint64 `json:"answer"`
	Reason         string `json:"reason"`
	Detail         any    `json:"detail"`
}

// Wait awaits this exact submission. Check Status for "done" or "unanswered".
// Canceling ctx detaches only this waiter; the agent continues running.
func (s *Submission) Wait(ctx context.Context) (Settlement, error) {
	var result Settlement
	if s.box.closing.Load() {
		return result, errors.New("pibox closed")
	}
	err := s.box.engine.Observe(ctx, map[string]any{"method": "wait", "id": s.id}, &result)
	return result, err
}
