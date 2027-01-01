# Provided tools

`github.com/dector/pibox/tools` exports `pibox.Option` constructors. No new
runtime dependency is needed for filesystem or time tools. Bash is optional.

## Register once, select per agent

Start with the smallest set of capabilities the task needs. For example,
to let an agent look up text but not enumerate directories or modify files:

```go
box, err := pibox.Open(ctx, pibox.WithProvider(model),
    tools.Read(root, tools.WithMaxReadBytes(16 << 10)),
    tools.Grep(root, tools.WithMaxResults(20)),
)
if err != nil { return err }
defer box.Close()

reader, err := box.Agent(ctx, "reader", pibox.AgentConfig{
    Tools: []string{"grep", "read"},
})
if err != nil { return err }
```

Or create the agent from a trusted script in that box:

```ts
const reader = await pi.agent({ id: "reader", tools: ["grep", "read"] })
return reader.ask("Find the file that defines the retry policy and summarize it.")
```

Reopening an agent ID does **not** change its tools. With SQLite, supply
matching registrations when reopening the box. Agent selection controls what
is offered to the model, not what trusted scripts in the box can access.

For a bundle, replace the individual registrations with **one** of:

```go
tools.ReadOnlyFS(root, tools.WithMaxResults(50)) // read, ls, find, grep
tools.FS(root)                                   // those four + write, edit
```

Combine these with `tools.Time()` or custom `pibox.WithTool` registrations.
`pibox.Options` groups options in order. Duplicate names make `Open` fail.

## Model inputs and results

Each tool takes a JSON object. `?` marks optional fields. Results are JSON
objects in the model's tool output. Invalid arguments and I/O errors fail the
call rather than silently returning empty results.

| Registration → name | Arguments | Result |
| --- | --- | --- |
| `Read(root)` → `read` | `path`, `offset?`, `limit?` | `text`, `truncated`, `nextOffset` if more lines remain |
| `Ls(root)` → `ls` | `path?` | Direct children: `{path, directory}` |
| `Find(root)` → `find` | `pattern`, `path?` | Recursive regular files: `{path}`. Go `path.Match` glob on basenames, e.g. `*.go` |
| `Grep(root)` → `grep` | `pattern`, `path?` | Recursive Go regex matches: `{path, line, text}` per matching line, numbered from 1 |
| `Write(root)` → `write` | `path`, `content` | `bytesWritten`. Creates parents and replaces the whole file, even for empty content |
| `Edit(root)` → `edit` | `path`, `oldText`, `newText` | `bytesWritten` for the resulting file. Requires exactly one nonempty literal match; empty replacement deletes it |
| `Time()` → `time` | `timezone?` | RFC 3339 `time` and `timezone`. Defaults to UTC; named zones use Go's `time.LoadLocation` |
| `Bash(dir)` → `bash` | `command` | `output` (combined stdout/stderr), `exitCode`, `truncated`. Nonzero exits are results; launch errors and timeouts fail the call |

### Filesystem behavior

- Use slash-separated paths relative to an existing root. Directory arguments
  default to `.`. Paths returned are relative to the root, not the search path.
- `read` starts at line `offset` (default 1). `limit` counts lines. Continue
  with `offset: nextOffset`. A first line larger than the byte budget fails
  instead of returning a partial line.
- `ls`, `find` and `grep` return `{items, truncated, skipped}` in lexical walk
  order. Narrow the path or pattern if truncated. Hidden files are included;
  `.gitignore` is not applied. Walks don't follow symlinks found in directories.
- File contents must be UTF-8 without NUL and at most 8 MiB. `grep` counts
  skipped binary and oversized files in `skipped`.
- `WithMaxReadBytes` defaults to 64 KiB of returned text and paths, excluding
  JSON encoding and metadata. `WithMaxResults` defaults to 100 items. These
  bound output, **not** the amount of work required to search a tree.
  Nonpositive limit and timeout options leave the previous setting unchanged.

**Choose a dedicated workspace.** Each call opens the configured directory
with [`os.OpenRoot`](https://pkg.go.dev/os#Root). Keep that path stable and
under application control. `os.Root` blocks traversal and symlink escapes, not
hard links, mounted filesystems or device access. Keep secrets and special
files outside the workspace. Model-visible text can reach your provider and
persist in conversation history. Writes are in-place, not transactional;
coordinate concurrent edits externally. Canceling a wait does not stop a tool.

## Bash is a separate privilege

Only register this in an environment where arbitrary commands from the model
are acceptable. **The working directory is not a sandbox.** Bash can access
other paths, use the network and start processes with the host user's rights.
Use external isolation if needed. Neither filesystem bundle includes Bash.

```go
tools.Bash(root,
    tools.WithTimeout(10*time.Second),
    tools.WithMaxOutputBytes(8 << 10),
    tools.WithEnv("PATH=/usr/bin:/bin", "LANG=C"),
)
```

The host must have `bash` on its `PATH`. Commands run with `--noprofile
--norc -c` and no interactive input. By default the host environment is not
passed through; `WithEnv` supplies the entire child environment. Bash may set
its own defaults. Output is drained even after the cap (default 64 KiB).
The default timeout is 30 seconds. On Unix cancellation targets the command's
process group; elsewhere it targets the shell. Detached or background jobs
may survive. Timeouts don't undo effects.
