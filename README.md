# pibox

Run trusted JavaScript and TypeScript with [Pi Durable](https://github.com/earendil-works/pi)
inside a Go application. The same named agents are available from Go and JS.
The binary embeds the guest bundle and runs it with [moejs](https://github.com/MoeForge/moejs).
No PWK checkout, Bun, Node, or npm install is needed to run it.

**Trusted scripts only.** A `Box` is a runtime and session, not a security
boundary. Scripts share a realm with Pi Durable and can use privileged bindings,
including raw SQL when SQLite is enabled, model requests and registered Go
handlers. Do not execute untrusted or model-generated code in this version.

[Integration guide](docs/README.md) · [Operational limits](docs/limits.md) · [Proposed roadmap](docs/roadmap.md)

The root Go API (`github.com/dector/pibox`) is declared in [main.go](main.go),
including aliases that expose the underlying types' exported fields and methods.
[`provider`](provider/) and [`tools`](tools/) are separate public packages.

## Try it offline

From the repository root with Go 1.27.1 or later:

```sh
go run ./examples/basic
# Answer: Paris.
```

[The example](examples/basic) runs a typed script, reads an assistant entry via
the upstream API and calls back into Go. For a simple text answer:

```go
package main

import (
    "context"
    "fmt"

    "github.com/dector/pibox"
    "github.com/dector/pibox/provider"
)

func main() {
    ctx := context.Background()
    box, err := pibox.Open(ctx, pibox.WithProvider(provider.Fake("Paris.")))
    if err != nil { panic(err) }
    defer box.Close()

    result, err := box.Run(ctx, `
        export default async function (pi, question) {
            const guide = await pi.agent({ id: "guide" })
            return guide.ask(question)
        }
    `, pibox.WithInput("What is the capital of France?"))
    if err != nil { panic(err) }
    fmt.Println(result)
}
```

`Fake` serves canned replies in order. Omit the provider for scripts that don't
need models. To use a real provider, replace `provider.Fake(...)` with:

```go
provider.OpenAICompatible{
    BaseURL: "http://localhost:11434/v1",
    Model:   "your-model",
    APIKey:  os.Getenv("MODEL_API_KEY"), // optional
}
```

One provider endpoint per box: streaming `POST /chat/completions` by default,
or `POST /responses` with `API: "responses"`. Go attaches the bearer token.
`Model` and `ThinkingLevel` are optional box defaults; a new agent can override
both. If neither layer specifies a field, pibox leaves it out of the request.
The endpoint decides which models and efforts it accepts. `ContextWindow` and
`MaxTokens` default to 128000 and 8192 and apply across the box. The managed
harness disables retries and compaction.

## Script interface

`box.RunFile(ctx, path, pibox.WithInput(value))` reads an ES module from disk.
`.ts` files support erasable types, not type checking. `Run` takes JS source.
Both await `export default (pi, input) => ...`. Inputs and results use JSON;
Go receives `any` (`float64` for numbers). Each run evaluates a fresh entry
module. Globals and the managed harness live until the box closes.

- `await pi.agent({ id, instructions, tools, model, thinkingLevel })` opens or
  creates a named agent. The default ID is `"default"`. These settings apply at
  **creation**. Reopening an existing ID does not reconfigure it.
- `await agent.ask(text, { requestId })` returns assistant text.
- `await agent.submit(text, { requestId })` returns an upstream submission.
  Use `await submission.wait(pi.context)` for its terminal record.
- `agent.conversation` and `await pi.harness()` are upstream objects. The box
  owns this harness; do not close it from a script. `pi.context`, `pi.models`
  and `pi.defaultModel` are available for lower-level operations.
- Runtime imports: `@earendil-works/pi-durable`, `@earendil-works/pi-ai/models`,
  and `@earendil-works/chord/context` (1.10.0). No filesystem module resolution
  or npm imports. Type-only imports can reference [js/pibox.d.ts](js/pibox.d.ts).

## Go agents and persistence

Add `pibox.WithSQLite("agents.db")` to `Open` for persistence. The default is
memory. Use a single live owner per database. Close before reopening, and supply
the same provider and tool registrations. This persists durable conversations,
not script execution stacks or arbitrary JS globals.

```go
agent, err := box.Agent(ctx, "guide", pibox.AgentConfig{})
if err != nil { return err }
submission, err := agent.Submit(ctx, pibox.Input{
    Content: "Where next?", RequestID: "trip-12",
})
if err != nil { return err }
result, err := submission.Wait(ctx)
if err != nil { return err }
if result.Status != "done" { return fmt.Errorf("unanswered: %s", result.Reason) }
answer, err := agent.Conversation().Entry(ctx, result.Answer)
if err != nil { return err }
fmt.Println(answer.Text())
```

`Submit` admits work. Reuse a nonempty request ID only for retries on the same
agent. `Wait` observes that submission, not the next idle event. Canceling a
wait detaches that observer without stopping the agent. Use `agent.Ask(ctx,
text)` instead for a one-shot text reply.

## Read conversation history

`agent.Conversation()` gives you the underlying conversation without another
model call. Run `go run ./examples/history` for an [offline example](examples/history/main.go).

```go
conversation := agent.Conversation()
query := pibox.EntryQuery{Order: "ascending", Limit: 25}
for {
    page, err := conversation.Entries(ctx, query)
    if err != nil { return err }
    for _, entry := range page.Entries {
        fmt.Println(entry.ID, entry.Kind, entry.Text())
    }
    if page.Next == nil { break }
    query.Cursor = page.Next
}
```

- The default query reads up to 50 entries, newest first. `MinEntryID` and
  `MaxEntryID` are inclusive. Pass `Next` unchanged to the same scan.
- History includes system and tool records, not just chat bubbles or the
  model's active context. `Text()` joins string content and text blocks.
  Inspect `Model` and `Data` for structured content, including tool calls.
- `conversation.Entry(ctx, id)` returns `pibox.ErrEntryNotFound` if the entry
  is missing or not visible in this conversation. After reopening SQLite,
  reopen the named agent before looking up a saved entry ID.

## Watch a live agent

Try `go run ./examples/streaming` to watch one reply from Go and TypeScript.
See the [streaming guide](docs/streaming.md) for UI and lifecycle patterns.

Attach **before** starting work. `Watch` queues like other calls, but once it
returns, updates can arrive during `Run`, `Ask` or `Wait`. The same watch follows
successive submissions from both Go and JS.

```go
func follow(ctx context.Context, agent *pibox.Agent, render func(pibox.AgentState)) error {
    watchCtx, stop := context.WithCancel(ctx)
    defer stop()
    watch, err := agent.Watch(watchCtx)
    if err != nil { return err }
    render(watch.Initial)
    if _, err := agent.Submit(ctx, pibox.Input{Content: "Where next?"}); err != nil {
        return err
    }
    for state := range watch.Updates {
        render(state) // replace the previous snapshot
    }
    return watch.Err()
}
```

- `Partial` is cumulative text for the current generation. **Replace, don't
  append.** Pi Durable batches progress (100 ms by default). Fast replies may
  have no visible partial. `AssistantID` and `AssistantText` describe the latest
  assistant entry in the watched window, which can include a tool request.
- `Busy` indicates an active run. `Tools` shows the current round's calls,
  statuses and any live output. `Failure` reports a run failure, distinct from
  `watch.Err()` reporting a broken subscription.
- Slow readers can miss intermediate states, including short tool calls. This
  is a live view, not a provider delta stream or an event log. Use `Wait` for
  the exact outcome of a submission.
- The channel stays open across idle periods. Cancel the watch context to
  detach, or close the box. Neither normal stop is a watch error.
- In JS use `await agent.conversation.watch(pi.context)` directly. Read
  `watch.value`, call `watch.start(listener)` and `await watch.stop()` when done.

## Opt-in tools

Import `github.com/dector/pibox/tools`. Register tools with the box, then
select names when **creating** an agent. Nothing is enabled by default.

```go
box, err := pibox.Open(ctx, pibox.WithProvider(model),
    tools.ReadOnlyFS("./workspace"), tools.Time(),
)
if err != nil { return err }
defer box.Close()

reader, err := box.Agent(ctx, "reader", pibox.AgentConfig{
    Tools: []string{"ls", "find", "grep", "read", "time"},
})
if err != nil { return err }
answer, err := reader.Ask(ctx, "Which files mention cancellation?")
if err != nil { return err }
fmt.Println(answer)
```

Use `tools.FS` instead of `tools.ReadOnlyFS` to add `write` and `edit`.
Neither includes `bash`, which grants **arbitrary host execution**.
See [provided tools](docs/tools.md) for individual registrations, limits,
JS selection and security considerations.

## Go callbacks

- `pibox.WithFunction("lookup", fn)` exposes `await pi.host.lookup(input)` to
  scripts. It does **not** give the model a tool. Await host calls before
  returning; the request context ends with the run.
- `pibox.WithTool(pibox.Tool{Name: "lookup", Description: "...", Parameters:
  schema}, fn)` registers a model tool. `schema` is an object JSON Schema
  (`map[string]any`). Enable it when creating an agent via `tools: ["lookup"]`
  or `pibox.AgentConfig{Tools: []string{"lookup"}}`. Tools can outlive admission
  and use the box lifetime. See [the HTTP round-trip test](internal/integration/provider_test.go).

Both accept `func(context.Context, I) (O, error)` with JSON-compatible types.
Handlers may run concurrently. Honor cancellation and don't synchronously call
back into the same box. Model tool arguments are untrusted; authorize actions
inside the handler, not just in the prompt.

## Lifecycle and limits

- `Open` takes an application-lifetime context. Always call `Close` to release
  resources, even after cancellation. Close waits up to five seconds for guest
  shutdown before interrupting the loop.
- Public calls serialize on one loop. Canceling a queued call leaves it usable.
  Canceling `Wait`, `Watch`, `Entry` or `Entries` detaches that observer.
  Canceling other active calls stops the runtime. Close and reopen it.
  Cancellation does not roll back an already committed admission.
- The engine retains imported module records. Bound the number of scripts per
  box for long-running services. Use separate boxes for independent sessions.

## Development

```sh
go test ./...
go test -race ./...
go vet ./...
```

Only changing the JS guest requires Bun 1.4.2. Run `go generate ./internal/guest`
to regenerate the embedded ESM and module exports. Commit them alongside the
sources. `bash scripts/bundle-moejs.sh --check-embed` checks reproducibility.
With JS dependencies installed, `tsc -p js` checks the TypeScript examples.
