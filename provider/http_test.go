package provider

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPPolicy(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		code       string
		retryAfter string
		wantCalls  int
	}{
		{"bad model", 400, "invalid_value", "", 1}, {"quota", 429, "insufficient_quota", "", 1}, {"cooldown", 429, "rate_limit_exceeded", "80", 1}, {"overload", 503, "unavailable", "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			payload := `{"error":{"code":"` + tc.code + `","type":"provider_error","param":"model","message":"untrusted"}}`
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				data, _ := io.ReadAll(r.Body)
				if string(data) != "request" {
					t.Error("body lost")
				}
				w.Header().Set("Retry-After", tc.retryAfter)
				w.Header().Set("X-Request-ID", "req_123")
				w.WriteHeader(tc.status)
				io.WriteString(w, payload)
			}))
			defer srv.Close()
			var got *ProviderError
			policy := HTTPPolicy{MaxRetries: 1, Observe: func(e *ProviderError) { got = e }}
			req, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL, strings.NewReader("request"))
			resp, err := policy.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			data, err := io.ReadAll(resp.Body)
			if err != nil || string(data) != payload || got == nil || got.Code != tc.code || got.Type != "provider_error" || got.Parameter != "model" || got.RequestID != "req_123" || got.Message != "untrusted" || strings.Contains(got.Error(), "untrusted") || got.HTTPStatus != tc.status || int(calls.Load()) != tc.wantCalls || got.Retries != tc.wantCalls-1 {
				t.Fatalf("unexpected result %+v, calls %d", got, calls.Load())
			}
		})
	}
}

func TestCancelBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(503)
		time.AfterFunc(50*time.Millisecond, cancel)
	}))
	defer srv.Close()
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL, strings.NewReader("test"))
	_, err := (HTTPPolicy{MaxRetries: 2}).RoundTrip(req)
	if err == nil || calls.Load() != 1 {
		t.Fatal("retried after cancellation")
	}
}

func TestHTTPAttempt(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var events []HTTPAttempt
	var observed []int
	policy := HTTPPolicy{
		MaxRetries: 1,
		Attempt:    func(a HTTPAttempt) { events = append(events, a) },
		Observe: func(e *ProviderError) {
			if e != nil {
				t.Errorf("unexpected terminal failure: %v", e)
			}
			observed = append(observed, len(events))
		},
	}
	req, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL, strings.NewReader("request"))
	resp, err := policy.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	req, _ = http.NewRequestWithContext(t.Context(), "POST", "unsupported://example.org", strings.NewReader("request"))
	if _, err := policy.RoundTrip(req); err == nil {
		t.Fatal("expected transport error")
	}
	want := []HTTPAttempt{
		{1, "start", 0}, {1, "finish", 503},
		{2, "start", 0}, {2, "finish", 200},
		{1, "start", 0}, {1, "finish", 0},
	}
	if !slices.Equal(events, want) {
		t.Errorf("events = %v, want %v", events, want)
	}
	if !slices.Equal(observed, []int{4, 6}) {
		t.Errorf("Observe ran after event counts %v, want [4 6]", observed)
	}
}
