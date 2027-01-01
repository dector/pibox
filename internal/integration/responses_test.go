package integration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dector/pibox"
	"github.com/dector/pibox/provider"
)

func TestResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model        string
			Input        []json.RawMessage
			Stream       bool
			Instructions *string
			Store        *bool
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "test" || len(req.Input) == 0 || !req.Stream || req.Store == nil || *req.Store || req.Instructions == nil || r.URL.Path != "/v1/responses" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("unexpected Responses request")
		}
		writeResponsesOK(w)
	}))
	defer server.Close()
	cfg := provider.OpenAICompatible{API: "responses", BaseURL: server.URL + "/v1", Model: "test", APIKey: "test-key"}
	box, err := pibox.Open(t.Context(), pibox.WithProvider(cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close()
	agent, err := box.Agent(t.Context(), "test", pibox.AgentConfig{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := agent.Ask(t.Context(), "Say OK")
	if err != nil || got != "OK" {
		t.Fatalf("got %q: %v", got, err)
	}
	cfg.API = "other"
	if _, err := provider.Resolve(cfg); err == nil {
		t.Error("unknown API accepted")
	}
}

func writeResponsesOK(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range []string{
		`{"type":"response.created","response":{"id":"resp_1"}}`,
		`{"type":"response.output_item.added","item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}`,
		`{"type":"response.content_part.added","part":{"type":"output_text","text":""}}`,
		`{"type":"response.output_text.delta","delta":"OK"}`,
		`{"type":"response.output_item.done","item":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"OK"}]}}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
	} {
		fmt.Fprintf(w, "data: %s\n\n", event)
	}
}
