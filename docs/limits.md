# Operational limits

## Trust and isolation

Run only scripts you trust as much as your Go application. A `Box` is **not a
sandbox**. Scripts share globals with the harness and can access privileged
bindings, including raw SQL when SQLite is enabled. Keeping the API key in Go
does not prevent a script from issuing billable model requests. Don't execute
model-generated code.

Treat model tool arguments as untrusted. Validate inputs and authorize actions
in the Go handler. Request IDs deduplicate conversation inputs, not external
side effects. Give writes to external systems their own idempotency checks.

## Cancellation and shutdown

Pass an application-lifetime context to `Open`, not an HTTP request context.
Always call `Close`, even after cancellation. Don't close `pi.harness()` from JS.

| What ends | Effect | Next step |
| --- | --- | --- |
| A queued Go call is canceled before dispatch | No guest call runs. | Keep using the box. |
| Go `Submission.Wait(ctx)` times out | Only this observer detaches. Work continues. | Call `Wait` again on the same receipt with a fresh context. |
| Go `Conversation.Entry` or `Entries` times out | Only the read detaches. | Retry the same lookup or page with a fresh context. |
| Go `Agent.Watch(ctx)` is canceled | Only this subscription detaches. Work continues. | Attach again for a fresh snapshot, not missed events. |
| An active `Run`, `RunFile`, `Agent`, `Ask` or `Submit` is canceled | The runtime stops, even if the script was waiting for a submission. A committed input may still exist. | Close the box. Reopen SQLite and retry with the original agent and request ID if admission was uncertain. |
| The `Open` context ends | The runtime stops and tool contexts are canceled. | Close the box and discard its handles. |

`Close` cancels tool contexts and allows up to five seconds for guest shutdown
before interrupting the loop. This is not a guarantee that external operations
have stopped. Handlers must honor cancellation.

## Throughput and state

- Public operations serialize through completion, including `Wait`. A slow
  answer can delay unrelated calls. [Watch](../README.md#watch-a-live-agent)
  serializes attachment only; updates continue during other calls. Use separate
  boxes for independent sessions.
- Go handlers can run concurrently. Protect shared state and never synchronously
  re-enter the same box from a handler. Script callbacks use the current request
  context; model tools use the box lifetime and may outlive `Submit`.
- The engine retains imported module records. Bound runs per box and monitor
  memory in long-lived services. A fresh entry module does not reset globals.
- Use **one live owner per SQLite database**. Close it before reopening with the
  same provider and tool registrations. Conversations persist; JS globals,
  execution stacks and Go handles do not. Memory storage is lost on close.
  A clean reopen is covered by `TestSQLiteReopen` in [box_test.go](../internal/integration/box_test.go);
  don't infer exactly-once execution across crashes.

## Script and provider compatibility

- `.ts` supports erasable types, not type checking. Use [the Pi declarations](../js/pibox.d.ts)
  for type-only imports. Runtime imports are limited to `@earendil-works/pi-durable`,
  `@earendil-works/pi-ai/models` and `@earendil-works/chord/context`.
  No filesystem or npm resolution is available.
- A box uses one provider endpoint for all agents. The real endpoint must
  stream `POST /chat/completions` or `POST /responses`, as configured. The Go
  client rejects redirects and has a five-minute timeout. There is no model
  discovery; the endpoint decides which model IDs and effort values it accepts.
- `ContextWindow` defaults to 128000 and `MaxTokens` to 8192. Set both to match
  the models used in the box. Automatic retries and compaction are off. Plan how to handle
  transient failures and long conversations before deploying.

[Integration guide](README.md) · [Proposed roadmap](roadmap.md)
