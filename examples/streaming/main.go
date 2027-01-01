// Run from the repository root with go run ./examples/streaming.
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/dector/pibox"
	"github.com/dector/pibox/provider"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	// A loopback model gives both observers time to see partial answers.
	server := httptest.NewServer(http.HandlerFunc(stream))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	box, err := pibox.Open(ctx, pibox.WithProvider(provider.OpenAICompatible{BaseURL: server.URL + "/v1", Model: "demo"}))
	if err != nil {
		return err
	}
	defer box.Close()
	agent, err := box.Agent(ctx, "guide", pibox.AgentConfig{})
	if err != nil {
		return err
	}
	watchCtx, stop := context.WithCancel(ctx)
	defer stop()
	watch, err := agent.Watch(watchCtx)
	if err != nil {
		return err
	}
	fmt.Println("Go: initially busy:", watch.Initial.Busy)
	done := make(chan struct{})
	go func() {
		defer close(done)
		last := ""
		for state := range watch.Updates {
			if state.Partial != "" && state.Partial != last {
				fmt.Println("Go partial:", state.Partial)
			}
			last = state.Partial
		}
	}()
	answer, err := box.RunFile(ctx, "examples/streaming/watch.ts")
	stop()
	<-done
	if err != nil {
		return err
	}
	fmt.Println("Answer:", answer)
	return watch.Err()
}

func stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, part := range []string{"The capital", " is", " Paris."} {
		fmt.Fprintf(w, `data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"demo","choices":[{"index":0,"delta":{"role":"assistant","content":%q},"finish_reason":null}]}`+"\n\n", part)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
	fmt.Fprint(w, `data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"demo","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`)
}
