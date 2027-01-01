// Package pibox embeds Pi Durable and runs trusted JavaScript in Go.
// A Box shares a single JS realm and durable session. It is not a security sandbox.
package pibox

import (
	"context"

	impl "github.com/dector/pibox/internal/pibox"
	"github.com/dector/pibox/provider"
)

// The aliases below also expose their exported fields and methods. Treat
// changes to those members in internal/pibox as changes to this public API.

// Box serializes operations on one shared, trusted runtime.
// Its methods are Agent, Close, Run, and RunFile.
type Box = impl.Box

// Option configures Open.
type Option = impl.Option

// Open starts a Box. ctx controls the runtime lifetime. Always call Close.
func Open(ctx context.Context, options ...Option) (*Box, error) {
	return impl.Open(ctx, options...)
}

// Options combines several options into one, applying them in order.
func Options(opts ...Option) Option {
	return impl.Options(opts...)
}

// WithMemoryStorage selects the default transient session.
func WithMemoryStorage() Option {
	return impl.WithMemoryStorage()
}

// WithSQLite persists the session in path. Only one Box may own it at a time.
func WithSQLite(path string) Option {
	return impl.WithSQLite(path)
}

// WithProvider sets the session's provider and agent defaults.
func WithProvider(p provider.Provider) Option {
	return impl.WithProvider(p)
}

// WithProviderHTTP observes model HTTP errors and optionally retries transient
// rejections. It never grants access to additional destinations.
func WithProviderHTTP(policy provider.HTTPPolicy) Option {
	return impl.WithProviderHTTP(policy)
}

// WithFunction exposes fn as await pi.host[name](input). Functions may run
// concurrently. They must not synchronously re-enter the same Box.
func WithFunction[I, O any](name string, fn func(context.Context, I) (O, error)) Option {
	return impl.WithFunction(name, fn)
}

// RunOption configures an individual script execution.
type RunOption = impl.RunOption

// WithInput passes a JSON-compatible value to the script's default export.
func WithInput(input any) RunOption {
	return impl.WithInput(input)
}

// Agent references a conversation in one live Box.
// Its methods are Ask, Conversation, ID, Submit, and Watch.
type Agent = impl.Agent

// AgentConfig supplies initial settings only when creating a named conversation.
type AgentConfig = impl.AgentConfig

// Input identifies an input. Reuse a nonempty RequestID to retry admission
// without adding a duplicate message to this conversation.
type Input = impl.Input

// Submission references a durable admission, not necessarily a reply.
// Its methods are ID and Wait.
type Submission = impl.Submission

// Settlement reports the terminal status of an input. Answer is an entry ID,
// not the text of the answer. Unanswered inputs include a Reason.
type Settlement = impl.Settlement

// Conversation references the underlying Durable conversation in one live Box.
// Its methods are Entries, Entry, and ID.
type Conversation = impl.Conversation

// Entry is a committed Durable record. ConversationID identifies its original
// conversation, which can be an ancestor of the one being read. Model contains
// the upstream messages, including non-text content such as tool calls.
// Its Text method extracts plain text.
type Entry = impl.Entry

// EntryQuery scans fork-aware history. Bounds are inclusive; zero omits a
// bound. Continue a scan by copying EntryPage.Next into Cursor.
type EntryQuery = impl.EntryQuery

// EntryPage contains a page of history. Next is an opaque continuation for
// the same scan, or nil when the scan is complete.
type EntryPage = impl.EntryPage

// ErrEntryNotFound means the ID is not visible in this conversation.
var ErrEntryNotFound = impl.ErrEntryNotFound

// AgentWatch exposes the state at attachment and subsequent replacements.
// Its Err method returns any watch failure after Updates closes.
type AgentWatch = impl.AgentWatch

// AgentState is a conversation snapshot, not a delta or submission settlement.
type AgentState = impl.AgentState

// ToolActivity describes a model-issued tool call. Output is live progress,
// not the final result; Entry identifies the result when available.
type ToolActivity = impl.ToolActivity

// RunFailure describes a run that ended without an answer.
type RunFailure = impl.RunFailure

// Tool describes a Go operation offered to a model. Parameters is an object JSON Schema.
type Tool = impl.Tool

// WithTool registers a tool. Select its name in AgentConfig.Tools to enable it.
// A tool may run after Submit returns; its context follows the Box lifetime.
func WithTool[I, O any](tool Tool, fn func(context.Context, I) (O, error)) Option {
	return impl.WithTool(tool, fn)
}
