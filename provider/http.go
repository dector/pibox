package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// ProviderError describes a rejected HTTP request. Treat provider-supplied
// fields as untrusted: never log or publish them without filtering.
type ProviderError struct {
	HTTPStatus                                int
	Code, Type, Message, Parameter, RequestID string
	Retryable                                 bool
	Retries                                   int
}

func (e *ProviderError) Error() string {
	return fmt.Sprintf("model provider returned HTTP %d", e.HTTPStatus)
}

// HTTPPolicy applies to individual requests before any stream is delivered.
// Observe runs once per terminal request, with nil on success or transport error.
// It may run concurrently for different agents and must not re-enter the Box.
type HTTPPolicy struct {
	MaxRetries int
	Observe    func(*ProviderError)
}

const maxErrorBody = 64 << 10

type restoredBody struct {
	io.Reader
	io.Closer
}

func inspect(resp *http.Response) *ProviderError {
	status := resp.StatusCode
	e := &ProviderError{HTTPStatus: status, RequestID: resp.Header.Get("X-Request-ID")}
	// Preserve the original body for the SDK, including non-JSON responses.
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody+1))
	resp.Body = restoredBody{io.MultiReader(bytes.NewReader(data), resp.Body), resp.Body}
	if err == nil && len(data) <= maxErrorBody {
		var envelope struct {
			Error struct{ Code, Type, Message, Param string }
		}
		if json.Unmarshal(data, &envelope) == nil {
			d := envelope.Error
			e.Code, e.Type, e.Message, e.Parameter = d.Code, d.Type, d.Message, d.Param
		}
	}
	switch status {
	case 408, 429, 500, 502, 503, 504:
		e.Retryable = resp.Header.Get("X-Should-Retry") != "false" && e.Code != "insufficient_quota" && e.Type != "insufficient_quota" && e.Code != "billing_hard_limit_reached"
	}
	return e
}

func retryDelay(h http.Header, n int) time.Duration {
	delay := time.Second << n
	if val := h.Get("Retry-After"); val != "" {
		if secs, err := strconv.ParseUint(val, 10, 32); err == nil {
			delay = max(delay, time.Duration(secs)*time.Second)
		} else if date, err := http.ParseTime(val); err == nil {
			delay = max(delay, time.Until(date))
		}
	}
	if ms, err := strconv.ParseUint(h.Get("Retry-After-Ms"), 10, 32); err == nil {
		delay = max(delay, time.Duration(ms)*time.Millisecond)
	}
	return delay
}

// RoundTrip never replays transport errors, accepted streams, or streaming request bodies.
func (p HTTPPolicy) RoundTrip(req *http.Request) (*http.Response, error) {
	var failure *ProviderError
	if p.Observe != nil {
		defer func() { p.Observe(failure) }()
	}
	for n := 0; ; n++ {
		failure = nil
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil || resp.StatusCode < 300 {
			return resp, err
		}
		failure = inspect(resp)
		failure.Retries = n
		if !failure.Retryable || n >= min(p.MaxRetries, 3) || req.GetBody == nil {
			return resp, nil
		}
		delay := retryDelay(resp.Header, n)
		if delay > 30*time.Second {
			return resp, nil
		}
		if deadline, ok := req.Context().Deadline(); ok && time.Until(deadline) <= delay {
			return resp, nil
		}
		resp.Body.Close()
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(delay):
		}
		next := req.Clone(req.Context())
		next.Body, err = req.GetBody()
		if err != nil {
			return nil, err
		}
		req = next
	}
}
