package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/dector/pibox"
	"github.com/dector/pibox/provider"
)

func nextState(t *testing.T, ctx context.Context, w *pibox.AgentWatch) pibox.AgentState {
	t.Helper()
	select {
	case s, ok := <-w.Updates:
		if !ok {
			t.Fatalf("watch ended: %v", w.Err())
		}
		return s
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		return pibox.AgentState{}
	}
}

func TestWatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	b, err := pibox.Open(ctx, pibox.WithProvider(provider.Fake("first", "second")))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	a, err := b.Agent(ctx, "shared", pibox.AgentConfig{})
	if err != nil {
		t.Fatal(err)
	}
	wc, stop := context.WithCancel(ctx)
	defer stop()
	w, err := a.Watch(wc)
	if err != nil {
		t.Fatal(err)
	}
	if w.Initial.ConversationID != a.ID() || w.Initial.Busy {
		t.Fatal(w.Initial)
	}
	if _, err := b.Run(ctx, `export default async pi => (await pi.agent({id:"shared"})).ask("hi")`); err != nil {
		t.Fatal(err)
	}
	for {
		s := nextState(t, ctx, w)
		if !s.Busy && s.AssistantID != 0 {
			if s.AssistantText != "first" {
				t.Fatal(s)
			}
			break
		}
	}
	stop()
	for range w.Updates {
	}
	if err := w.Err(); err != nil {
		t.Fatal(err)
	}
	other, err := a.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if other.Initial.AssistantText != "first" {
		t.Fatal(other.Initial)
	}
	if text, err := a.Ask(ctx, "again"); err != nil || text != "second" {
		t.Fatal(text, err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	for range other.Updates {
	}
	if err := other.Err(); err != nil {
		t.Fatal(err)
	}
}
