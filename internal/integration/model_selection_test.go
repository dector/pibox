package integration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dector/pibox"
	"github.com/dector/pibox/provider"
)

func TestOptionalModelAndThinkingLevel(t *testing.T) {
	for _, api := range []string{"chat", "responses"} {
		t.Run(api, func(t *testing.T) {
			payloads := make(chan map[string]any, 16)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
					http.Error(w, "bad body", http.StatusBadRequest)
					return
				}
				payloads <- payload
				if api == "responses" {
					writeResponsesOK(w)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"OK\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()

			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "agents.db")
			cfg := provider.OpenAICompatible{API: api, BaseURL: server.URL}
			open := func() *pibox.Box {
				t.Helper()
				box, err := pibox.Open(ctx, pibox.WithSQLite(path), pibox.WithProvider(cfg))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = box.Close() })
				return box
			}
			check := func(got any, err error, model, effort string) {
				t.Helper()
				if err != nil || got != "OK" {
					t.Fatalf("reply = %v, %v", got, err)
				}
				var p map[string]any
				select {
				case p = <-payloads:
				default:
					t.Fatal("no request captured")
				}
				assertField := func(key, want string) {
					t.Helper()
					if v, present := p[key]; present != (want != "") || (present && v != want) {
						t.Errorf("%s = %v (present = %t); want %q", key, v, present, want)
					}
				}
				assertField("model", model)
				if api == "chat" {
					assertField("reasoning_effort", effort)
					return
				}
				r, present := p["reasoning"]
				if effort == "" {
					if present {
						t.Errorf("unexpected reasoning: %v", r)
					}
				} else if obj, ok := r.(map[string]any); !ok || obj["effort"] != effort {
					t.Errorf("reasoning = %v; want effort %q", r, effort)
				}
			}
			ask := func(box *pibox.Box, id string, agentCfg pibox.AgentConfig, model, effort string) {
				t.Helper()
				agent, err := box.Agent(ctx, id, agentCfg)
				if err != nil {
					t.Fatal(err)
				}
				got, err := agent.Ask(ctx, "Say OK")
				check(got, err, model, effort)
			}

			box := open()
			ask(box, "omitted", pibox.AgentConfig{}, "", "")
			ask(box, "effort-only", pibox.AgentConfig{ThinkingLevel: "low"}, "", "low")
			ask(box, "model-only", pibox.AgentConfig{Model: "other/vendor:preview"}, "other/vendor:preview", "")
			if _, err := box.Agent(ctx, "bad", pibox.AgentConfig{ThinkingLevel: "extreme"}); err == nil || !strings.Contains(err.Error(), "thinking level") {
				t.Fatalf("invalid agent effort: %v", err)
			}
			if err := box.Close(); err != nil {
				t.Fatal(err)
			}

			cfg.Model, cfg.ThinkingLevel = "gateway-alias", "medium"
			box = open()
			ask(box, "inherits", pibox.AgentConfig{}, "gateway-alias", "medium")
			ask(box, "off", pibox.AgentConfig{ThinkingLevel: "off"}, "gateway-alias", "none")
			got, err := box.Run(ctx, `export default async pi => (await pi.agent({id: "js", model: "custom/x", thinkingLevel: "xhigh"})).ask("Say OK")`)
			check(got, err, "custom/x", "xhigh")
			ask(box, "omitted", pibox.AgentConfig{}, "", "")
			ask(box, "effort-only", pibox.AgentConfig{}, "", "low")
			ask(box, "model-only", pibox.AgentConfig{Model: "ignored", ThinkingLevel: "high"}, "other/vendor:preview", "")
		})
	}
}
