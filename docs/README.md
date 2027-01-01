# Using pibox

pibox is a Go library for running **trusted** JS and TypeScript with Pi Durable.
Use Go to manage the lifetime, storage, credentials and callbacks. Write the
conversation logic in Go, in a script, or split it across both. An agent name
identifies the same conversation on either side.

[Provided tools](tools.md) · [Streaming](streaming.md) · [Operational limits](limits.md) · [Proposed roadmap](roadmap.md) · [API overview](../README.md)

## Run the offline example

From the repository root with Go 1.27.1 or later:

```sh
go run ./examples/basic
# Answer: Paris.
```

[main.go](../examples/basic/main.go) opens a box with a canned model reply and
registers a Go formatter. [ask.ts](../examples/basic/ask.ts) submits the
question, waits for the result, reads the assistant entry and calls the formatter.
No API key or JS toolchain is needed. The compiled Go binary contains the Pi
runtime; `RunFile` still needs the entry script on disk.

## What runs where

| Component | Responsibility |
| --- | --- |
| [Go `Box`](../internal/pibox/box.go) | Owns one runtime and session. Connects storage, provider HTTP and Go handlers. |
| [moejs engine](../internal/engine/engine.go) | Loads the embedded bundle once. Serializes public calls on one event loop and evaluates a fresh entry module per run. |
| [JS guest](../js/main.js) | Opens the Pi Durable harness. Looks up or creates a named conversation in one transaction. Routes Go and script calls to that harness. |
| [SQLite bridge](../internal/storage/store.go) | Keeps one connection pinned so a Durable transaction can span multiple SQL calls. Without SQLite, the session lives in memory. |

Use `box.Run(ctx, source, pibox.WithInput(value))` for inline JS or `RunFile`
for `.js` and `.ts` files. Export a default function taking `(pi, input)`.
The box awaits its result. Inputs and outputs cross the boundary as JSON;
Go receives `any`, with numbers decoded as `float64`. Return data, not live
agent handles. Scripts that don't open agents can omit `WithProvider`.

## Share a conversation and retry a request

Use `Ask` for a text reply. Use Go's `Submit` → `Wait` when you need a stable
request ID, a receipt, or a deadline that only stops waiting. **Submission
means the input was accepted, not that the model answered.**

Save this as `main.go` in a temporary directory outside the checkout. From the
repository root, run `go run /path/to/main.go /path/to/agents.db` twice with
the same new database path.

```go
package main

import (
    "context"
    "fmt"
    "os"

    "github.com/dector/pibox"
    "github.com/dector/pibox/provider"
)

func main() {
    ctx := context.Background()
    box, err := pibox.Open(ctx,
        pibox.WithSQLite(os.Args[1]),
        pibox.WithProvider(provider.Fake("Paris.")),
    )
    if err != nil { panic(err) }
    defer box.Close()

    guide, err := box.Agent(ctx, "guide", pibox.AgentConfig{})
    if err != nil { panic(err) }
    input := pibox.Input{Content: "Capital of France?", RequestID: "trip-12"}
    sub, err := guide.Submit(ctx, input)
    if err != nil { panic(err) }
    result, err := sub.Wait(ctx)
    if err != nil { panic(err) }
    if result.Status != "done" { panic(result.Reason) }

    answer, err := guide.Conversation().Entry(ctx, result.Answer)
    if err != nil { panic(err) }
    fmt.Println(sub.ID(), result.Answer, answer.Text())
}
```

A script in the same box can access this conversation with `await pi.agent({ id: "guide" })`.

Both runs should print the same submission ID, assistant entry ID and `Paris.`.
`result.Answer` is an **entry ID**, not text. Reading the entry consumes no
model response. See [conversation history](../README.md#read-conversation-history)
for pagination or [ask.ts](../examples/basic/ask.ts) for the equivalent JS lookup.

- Give each new input a new request ID. Keep the name, content and nonempty
  request ID together if you may need to retry after losing the receipt.
- Reopening `guide` does not change its instructions, model, thinking level or
  tool selection. Set them on first creation. Use a new name for a differently
  configured agent.
- If `Wait` returns no Go error, still check `Status`. `unanswered` is a
  terminal result. Inspect `Reason` and `Detail`; retrying admission with the
  same ID is not a request for a fresh answer.

## Connect a model and Go handlers

Replace `provider.Fake("Paris.")` with the following configuration, adjusting
`BaseURL`, `Model` and token limits for the server:

```go
provider.OpenAICompatible{
    BaseURL: "http://localhost:11434/v1",
    Model:   "your-model",
    APIKey:  os.Getenv("MODEL_API_KEY"),
}
```

Supply the API prefix, not the full `/chat/completions` path. Go adds the
optional bearer token to the outgoing request. Use HTTPS for remote endpoints.

For both `Model` and `ThinkingLevel`, a new agent uses its own nonempty override
first, then the provider config. Set overrides in Go with `AgentConfig` or in
JS with `pi.agent({ model, thinkingLevel })`. If neither supplies a value, the
request omits the corresponding field. Model IDs are passed through as supplied.
There is no discovery or fallback; if the endpoint requires a model ID, supply one.
Thinking levels are `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, and `max`.
`off` sends an explicit effort of `none`; it is not the same as omitting effort.
Use values the endpoint accepts: pibox does not detect support or lower the effort.

Choose the callback by **who decides to invoke it**. Both accept a Go function
of type `func(context.Context, I) (O, error)` with JSON-compatible values.

| Caller | Register at `Open` | Invoke or enable |
| --- | --- | --- |
| Trusted script | `pibox.WithFunction("format", fn)` | `await pi.host.format(value)` before returning from the script. |
| Model | `pibox.WithTool(spec, fn)` with an object JSON Schema in `spec.Parameters` | Select `spec.Name` in `AgentConfig.Tools` or JS `tools` when creating the agent. |

Registering a function does not expose it to the model. For a complete tool
schema, handler and simulated streaming exchange, see `TestToolRoundTrip` in
[provider_test.go](../internal/integration/provider_test.go). Check the [lifetime and trust rules](limits.md)
before giving handlers access to external systems.

### Stateless Responses gateways

Set `provider.OpenAICompatible.API` to `"responses"` for streaming `POST /responses` rather than the default `"chat"` (`POST /chat/completions`). Supply the same API prefix. Only the chosen endpoint is allowed. Responses sends full history, explicit instructions and `store: false`; it omits prompt cache keys and the output token limit for compatibility with raw Codex gateways. No automatic protocol fallback occurs.

### HTTP diagnostics and retries

`pibox.WithProviderHTTP(provider.HTTPPolicy{MaxRetries: 2, Attempt: attempt, Observe: observe})` opts into structured diagnostics at the HTTP boundary. Both callbacks are optional and shared by the box. Events from concurrent requests can interleave.

`attempt` receives a `provider.HTTPAttempt` before each transport call (`Phase: "start"`) and when headers arrive or transport fails (`Phase: "finish"`), without waiting for the body. `Number` starts at 1 per request and increments on retries. `Status` is the HTTP status, or zero on start or transport error. No bodies, headers, URLs or error details are passed.

`observe` runs once per request after retries. It receives a `*provider.ProviderError` for a rejected request, nil otherwise. Isolate attempts in separate boxes when correlating errors. Treat all strings as private, untrusted provider data. Only HTTP status is included in `Error()`. JSON parsing is bounded at 64 KiB.

Retries default to zero (maximum three). Only replayable POSTs rejected with 408, 429, 500, 502, 503 or 504 are eligible; explicit quota exhaustion and `X-Should-Retry: false` suppress retries. Backoff starts at one second and doubles. Longer `Retry-After` delays are respected up to 30 seconds; longer cooldowns skip automatic retries. Transport errors and already accepted streams are never replayed by this policy.
