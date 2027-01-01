package pibox_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/dector/pibox"
	"github.com/dector/pibox/provider"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestChatCompletions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected provider request: %s %s %v", r.Method, r.URL, r.Header)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"Paris."},"finish_reason":null}]}

data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	b, err := pibox.Open(ctx, pibox.WithProvider(provider.OpenAICompatible{BaseURL: server.URL + "/v1", Model: "test", APIKey: "test-key"}))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	got, err := b.Run(ctx, `export default async pi => (await pi.agent()).ask('France?')`)
	if err != nil || got != "Paris." {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestToolRoundTrip(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			if !strings.Contains(string(body), `"name":"lookup"`) {
				t.Errorf("missing tool in %s", body)
			}
			fmt.Fprint(w, `data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"id\":42}"}}]},"finish_reason":null}]}

data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}

data: [DONE]

`)
			return
		}
		if !strings.Contains(string(body), "record-42") {
			t.Errorf("missing tool result in %s", body)
		}
		fmt.Fprint(w, `data: {"id":"2","object":"chat.completion.chunk","created":2,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"Found"},"finish_reason":"stop"}]}

data: [DONE]

`)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	b, err := pibox.Open(ctx, pibox.WithProvider(provider.OpenAICompatible{BaseURL: server.URL + "/v1", Model: "test"}), pibox.WithTool(pibox.Tool{Name: "lookup", Description: "Look up a record", Parameters: map[string]any{"type": "object", "properties": map[string]any{"id": map[string]string{"type": "integer"}}}}, func(ctx context.Context, in struct{ ID int }) (string, error) {
		return fmt.Sprintf("record-%d", in.ID), ctx.Err()
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	a, err := b.Agent(ctx, "helper", pibox.AgentConfig{Tools: []string{"lookup"}})
	if err != nil {
		t.Fatal(err)
	}
	text, err := a.Ask(ctx, "Find record 42")
	if err != nil || text != "Found" || calls.Load() != 2 {
		t.Fatalf("got %q, %v, calls=%d", text, err, calls.Load())
	}
}

func TestCancelWait(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}

data: [DONE]

`)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	b, err := pibox.Open(ctx, pibox.WithProvider(provider.OpenAICompatible{BaseURL: server.URL + "/v1", Model: "test"}))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	a, err := b.Agent(ctx, "helper", pibox.AgentConfig{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.Submit(ctx, pibox.Input{Content: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	short, stop := context.WithTimeout(ctx, 40*time.Millisecond)
	defer stop()
	_, err = s.Wait(short)
	close(release)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wait: %v", err)
	}
	got, err := s.Wait(ctx)
	if err != nil || got.Status != "done" {
		t.Fatalf("settlement: %+v, %v", got, err)
	}
}
