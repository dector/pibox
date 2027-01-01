package pibox_test

import (
	"context"
	"fmt"
	"github.com/dector/pibox"
	"github.com/dector/pibox/provider"
	"net/http"
	"net/http/httptest"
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
