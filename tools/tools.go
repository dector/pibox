// Package tools provides opt-in model tools for pibox. Register options at Open,
// then select tool names when creating each agent. None provides a sandbox.
package tools

import (
	"context"
	"time"

	"github.com/dector/pibox"
)

const defaultBytes = 64 << 10

type object = map[string]any

func spec(name, description string, properties object, required ...string) pibox.Tool {
	schema := object{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return pibox.Tool{Name: name, Description: description, Parameters: schema}
}

func str(description string) object { return object{"type": "string", "description": description} }

// Time registers time, returning the current instant in UTC or an IANA zone.
func Time() pibox.Option {
	tool := spec("time", "Get current local date and time in a timezone.", object{
		"timezone": str("IANA timezone, e.g. Asia/Tokyo; defaults to UTC"),
	})
	return pibox.WithTool(tool, func(ctx context.Context, in struct{ Timezone string }) (object, error) {
		zone, err := time.LoadLocation(in.Timezone)
		if err != nil {
			return nil, err
		}
		return object{"time": time.Now().In(zone).Format(time.RFC3339), "timezone": zone.String()}, ctx.Err()
	})
}
