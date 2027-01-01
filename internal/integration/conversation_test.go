package integration_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/dector/pibox"
	"github.com/dector/pibox/provider"
)

func TestConversationHistory(t *testing.T) {
	for _, backend := range []string{"memory", "sqlite"} {
		t.Run(backend, func(t *testing.T) {
			ctx := t.Context()
			store := pibox.WithMemoryStorage()
			if backend == "sqlite" {
				store = pibox.WithSQLite(filepath.Join(t.TempDir(), "agents.db"))
			}
			open := func() (*pibox.Box, *pibox.Agent) {
				t.Helper()
				box, err := pibox.Open(context.Background(), store, pibox.WithProvider(provider.Fake("Paris.", "Rome.")))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := box.Close(); err != nil {
						t.Error(err)
					}
				})
				agent, err := box.Agent(ctx, "guide", pibox.AgentConfig{})
				if err != nil {
					t.Fatal(err)
				}
				return box, agent
			}
			box, agent := open()
			if _, err := box.Run(ctx, `export default async pi => (await pi.agent({id:"guide"})).ask("France?")`); err != nil {
				t.Fatal(err)
			}
			sub, err := agent.Submit(ctx, pibox.Input{Content: "Italy?"})
			if err != nil {
				t.Fatal(err)
			}
			result, err := sub.Wait(ctx)
			if err != nil || result.Status != "done" {
				t.Fatal(result, err)
			}
			if backend == "sqlite" {
				if err := box.Close(); err != nil {
					t.Fatal(err)
				}
				box, agent = open()
			}
			c := agent.Conversation()
			if c.ID() != result.ConversationID {
				t.Fatal(c.ID())
			}
			answer, err := c.Entry(ctx, result.Answer)
			if err != nil || answer.ID != result.Answer || answer.Kind != "pi.assistant" || answer.Text() != "Rome." || answer.ConversationID != c.ID() {
				t.Fatal(answer, err)
			}
			other, err := box.Agent(ctx, "other", pibox.AgentConfig{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := other.Conversation().Entry(ctx, result.Answer); !errors.Is(err, pibox.ErrEntryNotFound) {
				t.Fatalf("cross-conversation lookup: %v", err)
			}
			q := pibox.EntryQuery{Limit: 1}
			wantPages := []string{"Rome.", "Italy?", "Paris.", "", "France?"}
			for i, want := range wantPages {
				page, err := c.Entries(ctx, q)
				if err != nil || len(page.Entries) != 1 || page.Entries[0].Text() != want {
					t.Fatalf("page %d: %+v %v", i, page, err)
				}
				if want == "" && page.Entries[0].Kind != "pi.system" {
					t.Fatal(page)
				}
				q.Cursor = page.Next
				if q.Cursor == nil && i+1 < len(wantPages) {
					t.Fatalf("missing cursor after page %d", i)
				}
			}
			page, err := c.Entries(ctx, pibox.EntryQuery{MinEntryID: result.Entry, MaxEntryID: result.Answer, Order: "ascending"})
			if err != nil || len(page.Entries) != 2 || page.Entries[0].ID != result.Entry || page.Entries[1].ID != result.Answer || page.Next != nil {
				t.Fatal(page, err)
			}
			canceled, stop := context.WithCancel(ctx)
			stop()
			if _, err := c.Entries(canceled, pibox.EntryQuery{}); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if _, err := c.Entry(ctx, result.Entry); err != nil {
				t.Fatal(err)
			}
		})
	}
}
