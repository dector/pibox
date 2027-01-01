# Watching a live agent

Run both observers from the repository root:

```sh
go run ./examples/streaming
```

[Go](../examples/streaming/main.go) starts a loopback HTTP server that sends a
canned reply in three parts. [TypeScript](../examples/streaming/watch.ts) asks
one question. Both watch `guide` in the same box. No API key, external service
or JS installation is needed. A typical run includes:

```text
Go partial: The capital
TS partial: The capital
Go partial: The capital is
TS partial: The capital is
Answer: The capital is Paris.
```

Order and intermediate updates vary. The HTTP stream carries provider deltas;
the watches carry **conversation snapshots**. Pi Durable batches progress
(100 ms by default), so short responses can finish without a visible partial.

## Rendering a chat UI

1. Attach before calling `Ask`, `Run` or `Wait`. Attachment uses the box's
   serialized request queue; ongoing updates do not. Render `watch.Initial`
   even if the agent is already busy.
2. Read `watch.Updates` concurrently with a blocking call. Replace the draft
   with `Partial`, including when it becomes empty. Appending it duplicates
   text. A new generation can start after a tool round.
3. Display `Tools` by `CallID` for the current round. `Status` may be `pending`,
   `running`, `waiting`, `sleeping` or `done`. `Output` is live progress, not the
   result. `Entry` identifies a recorded result when available. A fast tool
   may disappear between snapshots.
4. Use `AssistantID` to distinguish committed assistant entries. The latest one
   can be a tool request or a previous turn. For the answer to **your** input,
   use `Ask` or `Submit` → `Wait` and check `Status`. Neither `Busy == false`
   nor a nonempty `AssistantText` identifies a particular submission.

A slow Go reader gets the newest pending state, not a backlog. Use history for
committed entries, not a watch as an audit log. `Failure` describes a failed
run; it does not end the subscription.

## Lifetime

- **Go:** use a separate cancelable context for `Watch`. Cancel it when leaving
  the screen, then drain `Updates` and check `watch.Err()` for observer errors.
  `Err()` blocks until the watch ends. One watch can cover many turns.
- **JS/TS:** read `watch.value` before `watch.start(listener)`. The upstream
  view includes a transcript window and `docs["pi.live"]`. Await `watch.stop()`
  in `finally`. The example uses `return await` so the watch stays attached
  until the answer arrives.
- Detaching either observer leaves the other observer and the agent running.
  Canceling an active `Run` or `Ask` instead stops the runtime. See
  [cancellation and shutdown](limits.md#cancellation-and-shutdown).
