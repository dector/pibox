package pibox

import (
	"context"
	"errors"
	"fmt"

	"github.com/dector/pibox/internal/host"
)

// Tool describes a Go operation offered to a model. Parameters is an object JSON Schema.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// WithTool registers a tool. Select its name in AgentConfig.Tools to enable it.
// A tool may run after Submit returns; its context follows the Box lifetime.
func WithTool[I, O any](tool Tool, fn func(context.Context, I) (O, error)) Option {
	return func(c *config) error {
		if tool.Name == "" || tool.Parameters["type"] != "object" || fn == nil {
			return errors.New("tool requires a name, object parameters and handler")
		}
		if _, ok := c.handlers[tool.Name]; ok {
			return fmt.Errorf("duplicate tool %q", tool.Name)
		}
		c.handlers[tool.Name] = host.New(fn)
		c.tools = append(c.tools, tool)
		return nil
	}
}
