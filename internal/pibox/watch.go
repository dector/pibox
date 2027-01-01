package pibox

import (
	"context"
	"encoding/json"
	"errors"
)

// AgentState is a conversation snapshot, not a delta or submission settlement.
type AgentState struct {
	ConversationID uint64 `json:"conversationId"`
	Busy           bool   `json:"busy"`    // a run is active
	Partial        string `json:"partial"` // cumulative text of the current generation
	// Latest assistant entry in the watched transcript window, including tool rounds.
	AssistantID   uint64         `json:"assistantId"`
	AssistantText string         `json:"assistantText"`
	Tools         []ToolActivity `json:"tools"` // current model-issued round, in call order
	Failure       *RunFailure    `json:"failure"`
}

// ToolActivity describes a model-issued tool call. Output is live progress,
// not the final result; Entry identifies the result when available.
type ToolActivity struct {
	CallID string `json:"callId"`
	Name   string `json:"name"`
	Status string `json:"status"` // pending, running, sleeping, waiting or done
	Output string `json:"output"`
	Entry  uint64 `json:"entry"`
}

// RunFailure describes a run that ended without an answer.
type RunFailure struct {
	Reason string   `json:"reason"`
	Detail string   `json:"detail"`
	Inputs []uint64 `json:"inputs"`
}

// AgentWatch exposes the state at attachment and subsequent replacements.
type AgentWatch struct {
	Initial AgentState
	Updates <-chan AgentState
	done    chan struct{}
	err     error
}

// Err waits for Updates to close and returns a watch failure, if any.
// Context cancellation and box shutdown are normal stops.
func (w *AgentWatch) Err() error { <-w.done; return w.err }

// Watch follows this conversation across submissions from Go and JS. Cancel
// ctx to detach without interrupting the agent. Intermediate states may be
// coalesced; use Submission.Wait to track a specific input to completion.
func (a *Agent) Watch(ctx context.Context) (*AgentWatch, error) {
	if a.box.closing.Load() {
		return nil, errors.New("pibox closed")
	}
	ctx, cancel := context.WithCancel(ctx)
	updates := make(chan AgentState, 1)
	w := &AgentWatch{Updates: updates, done: make(chan struct{})}
	// Only the loop publishes raw messages. Never block it on a slow reader,
	// and don't close raw: a final callback can race with detachment.
	raw := make(chan string, 1)
	e := a.box.engine
	err := e.Subscribe(ctx, map[string]any{"method": "watch", "id": a.id}, &w.Initial, func(s string) { replacePending(raw, s) })
	if err != nil {
		cancel()
		return nil, err
	}
	go func() {
		defer close(w.done)
		defer close(updates)
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case <-e.Done():
				return
			case s := <-raw:
				var msg struct {
					Value      AgentState
					End, Error string
				}
				if err := json.Unmarshal([]byte(s), &msg); err != nil {
					w.err = err
					return
				}
				if msg.End != "" {
					if msg.Error != "" {
						w.err = errors.New(msg.Error)
					}
					return
				}
				replacePending(updates, msg.Value)
			}
		}
	}()
	return w, nil
}

// Single producer, capacity one. A reader may already have drained the slot.
func replacePending[T any](ch chan T, v T) {
	select {
	case <-ch:
	default:
	}
	ch <- v
}
