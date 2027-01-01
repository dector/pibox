// Package provider configures the model used by a pibox session.
package provider

import (
	"errors"
	"net/url"
	"slices"
	"strings"
)

// Provider is either Fake or OpenAICompatible.
type Provider interface{ configuration() (Config, error) }

// Config is the normalized configuration for the embedded guest.
type Config struct {
	Kind      string   `json:"kind"`
	Responses []string `json:"responses,omitempty"`
	OpenAICompatible
}

type fake []string

// Fake supplies a sequence of text answers without network access.
func Fake(responses ...string) Provider       { return fake(slices.Clone(responses)) }
func (f fake) configuration() (Config, error) { return Config{Kind: "fake", Responses: f}, nil }

// OpenAICompatible uses streaming chat completions by default. BaseURL includes the API
// prefix (e.g. /v1). The optional API key is added by Go, not sent into JS.
type OpenAICompatible struct {
	API           string `json:"api,omitempty"` // "chat" (default) or "responses"
	BaseURL       string `json:"baseURL"`
	APIKey        string `json:"-"`
	Model         string `json:"model"`
	ContextWindow int    `json:"contextWindow"`
	MaxTokens     int    `json:"maxTokens"`
}

func (p OpenAICompatible) configuration() (Config, error) {
	if p.API != "" && p.API != "chat" && p.API != "responses" {
		return Config{}, errors.New("expected provider API chat or responses")
	}
	p.BaseURL = strings.TrimRight(p.BaseURL, "/")
	u, err := url.Parse(p.BaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return Config{}, errors.New("expected an HTTP(S) provider base URL without credentials, query or fragment")
	}
	if strings.TrimSpace(p.Model) == "" {
		return Config{}, errors.New("provider model is required")
	}
	if p.ContextWindow == 0 {
		p.ContextWindow = 128000
	}
	if p.MaxTokens == 0 {
		p.MaxTokens = 8192
	}
	if p.MaxTokens < 1 || p.ContextWindow < p.MaxTokens {
		return Config{}, errors.New("invalid model token limits")
	}
	return Config{Kind: "openai", OpenAICompatible: p}, nil
}

// Resolve validates and normalizes a provider.
func Resolve(p Provider) (Config, error) {
	if p == nil {
		return Config{}, errors.New("nil provider")
	}
	return p.configuration()
}
