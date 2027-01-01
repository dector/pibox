// Package provider configures the model used by a pibox session.
package provider

import "slices"

// Config is a model backend. The zero value leaves model access disabled.
type Config struct {
	Kind          string   `json:"kind"`
	Responses     []string `json:"responses,omitempty"`
	BaseURL       string   `json:"baseURL,omitempty"`
	APIKey        string   `json:"apiKey,omitempty"`
	Model         string   `json:"model,omitempty"`
	ContextWindow int      `json:"contextWindow,omitempty"`
	MaxTokens     int      `json:"maxTokens,omitempty"`
}

// Fake supplies a sequence of text answers without network access.
func Fake(responses ...string) Config {
	return Config{Kind: "fake", Responses: slices.Clone(responses)}
}
