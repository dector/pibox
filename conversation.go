package pibox

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// Conversation references the underlying Durable conversation in one live Box.
type Conversation struct {
	box *Box
	id  uint64
}

// Conversation returns the agent's conversation without making a guest call.
func (a *Agent) Conversation() *Conversation { return &Conversation{box: a.box, id: a.id} }

// ID returns the conversation ID within this session.
func (c *Conversation) ID() uint64 { return c.id }

// Entry is a committed Durable record. ConversationID identifies its original
// conversation, which can be an ancestor of the one being read. Model contains
// the upstream messages, including non-text content such as tool calls.
type Entry struct {
	ID             uint64           `json:"id"`
	ConversationID uint64           `json:"conversationId"`
	Kind           string           `json:"kind"`
	Model          []map[string]any `json:"model,omitempty"`
	Data           any              `json:"data,omitempty"`
	Head           uint64           `json:"head,omitempty"`
	Edits          []map[string]any `json:"edits,omitempty"`
	ByTaskID       uint64           `json:"byTaskId,omitempty"`
}

// Text concatenates plain strings and text blocks in model order. It excludes
// thinking, tool arguments, images and application-specific data.
func (e Entry) Text() string {
	var text strings.Builder
	for _, message := range e.Model {
		switch content := message["content"].(type) {
		case string:
			text.WriteString(content)
		case []any:
			for _, item := range content {
				block, _ := item.(map[string]any)
				if block["type"] == "text" {
					s, _ := block["text"].(string)
					text.WriteString(s)
				}
			}
		}
	}
	return text.String()
}

// EntryQuery scans fork-aware history. Bounds are inclusive; zero omits a
// bound. Continue a scan by copying EntryPage.Next into Cursor.
type EntryQuery struct {
	MinEntryID uint64          `json:"minEntryId,omitempty"`
	MaxEntryID uint64          `json:"maxEntryId,omitempty"`
	Order      string          `json:"order,omitempty"` // "ascending" or "descending" (default)
	Limit      int             `json:"limit"`           // zero selects 50
	Cursor     json.RawMessage `json:"cursor,omitempty"`
}

// EntryPage contains a page of history. Next is an opaque continuation for
// the same scan, or nil when the scan is complete.
type EntryPage struct {
	Entries []Entry         `json:"items"`
	Next    json.RawMessage `json:"next,omitempty"`
}

// Entries reads committed history, not just the model's active context.
// Canceling ctx detaches the read without stopping the box.
func (c *Conversation) Entries(ctx context.Context, q EntryQuery) (EntryPage, error) {
	if c.box.closing.Load() {
		return EntryPage{}, errors.New("pibox closed")
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	const maxSafeInteger = 1<<53 - 1
	if q.Limit < 0 || uint64(q.Limit) > maxSafeInteger || q.MinEntryID > maxSafeInteger || q.MaxEntryID > maxSafeInteger {
		return EntryPage{}, errors.New("invalid entry limit or ID")
	}
	if q.Order != "" && q.Order != "ascending" && q.Order != "descending" {
		return EntryPage{}, errors.New("invalid entry order")
	}
	var page EntryPage
	err := c.box.engine.Observe(ctx, map[string]any{"method": "entries", "id": c.id, "query": q}, &page)
	return page, err
}

// ErrEntryNotFound means the ID is not visible in this conversation.
var ErrEntryNotFound = errors.New("entry not found in conversation")

// Entry looks up one visible entry by ID, returning ErrEntryNotFound if absent.
func (c *Conversation) Entry(ctx context.Context, id uint64) (Entry, error) {
	if id == 0 {
		return Entry{}, ErrEntryNotFound
	}
	page, err := c.Entries(ctx, EntryQuery{MinEntryID: id, MaxEntryID: id, Limit: 1})
	if err != nil {
		return Entry{}, err
	}
	if len(page.Entries) == 0 {
		return Entry{}, ErrEntryNotFound
	}
	return page.Entries[0], nil
}
