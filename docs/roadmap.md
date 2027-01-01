# Proposed roadmap

These are suggested priorities, not release commitments. The [operational
limits](limits.md) describe what callers can rely on today.

| Priority | Problem | Proposed next step and acceptance check |
| --- | --- | --- |
| 1. Recovery | Go receipts belong to a live box. Retrying admission requires the original input. | Add Go lookup by durable submission ID and answer retrieval. Test reopening SQLite after admission and after settlement, including abrupt process exit. Verify the same submission is found without adding another input. |
| 2. Cancellation | A request timeout during an active call can stop unrelated work. | Investigate per-call cancellation. Test that a timed-out request leaves a second agent usable, and distinguish stopping an observer from stopping work. |
| 3. Long-lived boxes | Every script run creates another module record. | Benchmark repeated `Run` and `RunFile` calls. Measure retained memory and evaluate module reuse or box rotation while preserving fresh entry state and durable conversations. |
| 4. Model operations | Applications must manage context limits and transient errors themselves. | Evaluate opt-in retry and compaction policies. Test a transient streaming failure and a full context window, checking for duplicate tool effects before enabling retries. |

Keep the trusted-script boundary explicit throughout. Running untrusted code
would need a separate isolation design and threat model, not just more import
restrictions.

[Integration guide](README.md)
