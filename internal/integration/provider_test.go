package integration_test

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
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected provider request: %s %s %v", r.Method, r.URL, r.Header)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":"Par"},"finish_reason":null}]}

`)
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, `data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"content":"is."},"finish_reason":null}]}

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
	a, err := b.Agent(ctx, "default", pibox.AgentConfig{})
	if err != nil {
		t.Fatal(err)
	}
	wc, stop := context.WithCancel(ctx)
	defer stop()
	watch, err := a.Watch(wc)
	if err != nil {
		t.Fatal(err)
	}
	type reply struct {
		value any
		err   error
	}
	result := make(chan reply, 1)
	go func() {
		got, err := b.Run(ctx, `export default async pi => (await pi.agent()).ask('France?')`)
		result <- reply{got, err}
	}()
	for {
		state := nextState(t, ctx, watch)
		if state.Busy && state.Partial == "Par" {
			break
		}
	}
	stop()
	for range watch.Updates {
	}
	close(release)
	answer := <-result
	got, err := answer.value, answer.err
	if err != nil || got != "Paris." {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestToolRoundTrip(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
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
		select {
		case <-release:
		case <-ctx.Done():
		}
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
	watch, err := a.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := a.Submit(ctx, pibox.Input{Content: "Find record 42"})
	if err != nil {
		t.Fatal(err)
	}
	for {
		state := nextState(t, ctx, watch)
		if len(state.Tools) == 1 && state.Tools[0].Status == "running" {
			tool := state.Tools[0]
			if tool.Name != "lookup" || tool.CallID != "call_1" || !state.Busy {
				t.Fatal(state)
			}
			break
		}
	}
	close(release)
	settled, err := sub.Wait(ctx)
	if err != nil || settled.Status != "done" {
		t.Fatal(settled, err)
	}
	var text string
	for {
		state := nextState(t, ctx, watch)
		if !state.Busy && state.AssistantID == settled.Answer {
			text = state.AssistantText
			break
		}
	}
	if text != "Found" || calls.Load() != 2 {
		t.Fatalf("got %q, calls=%d", text, calls.Load())
	}
	page, err := a.Conversation().Entries(ctx, pibox.EntryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	var toolResult, toolCall bool
	for _, entry := range page.Entries {
		switch entry.Kind {
		case "pi.tool-result":
			toolResult = entry.Text() == "record-42"
		case "pi.assistant":
			if entry.ID != settled.Answer {
				toolCall = entry.Text() == "" && len(entry.Model) > 0
			}
		}
	}
	if !toolResult || !toolCall {
		t.Fatalf("missing tool round: %+v", page)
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
