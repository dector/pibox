// Package pibox embeds Pi Durable and runs trusted JavaScript in Go.
// A Box shares a single JS realm and durable session. It is not a security sandbox.
package pibox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/dector/pibox/internal/engine"
	"github.com/dector/pibox/internal/guest"
	"github.com/dector/pibox/internal/host"
	"github.com/dector/pibox/internal/storage"
	"github.com/dector/pibox/provider"
)

type config struct {
	path       *string
	provider   *provider.Config
	httpPolicy *provider.HTTPPolicy
	functions  map[string]host.Function
	handlers   map[string]host.Function
	tools      []Tool
}

// Option configures Open.
type Option func(*config) error

// Options combines several options into one, applying them in order.
func Options(opts ...Option) Option {
	return func(c *config) error {
		for _, opt := range opts {
			if err := opt(c); err != nil {
				return err
			}
		}
		return nil
	}
}

// WithMemoryStorage selects the default transient session.
func WithMemoryStorage() Option { return func(c *config) error { c.path = nil; return nil } }

// WithSQLite persists the session in path. Only one Box may own it at a time.
func WithSQLite(path string) Option { return func(c *config) error { c.path = &path; return nil } }

// WithProviderHTTP observes model HTTP errors and optionally retries transient
// rejections. It never grants access to additional destinations.
func WithProviderHTTP(policy provider.HTTPPolicy) Option {
	return func(c *config) error {
		if policy.MaxRetries < 0 || policy.MaxRetries > 3 {
			return errors.New("expected 0 to 3 provider retries")
		}
		c.httpPolicy = &policy
		return nil
	}
}

// WithProvider sets the session's default model.
func WithProvider(p provider.Provider) Option {
	return func(c *config) error {
		cfg, err := provider.Resolve(p)
		if err != nil {
			return err
		}
		c.provider = &cfg
		return nil
	}
}

// WithFunction exposes fn as await pi.host[name](input). Functions may run
// concurrently. They must not synchronously re-enter the same Box.
func WithFunction[I, O any](name string, fn func(context.Context, I) (O, error)) Option {
	return func(c *config) error {
		if name == "" || name == "then" || fn == nil {
			return errors.New("invalid host function")
		}
		if _, ok := c.functions[name]; ok {
			return fmt.Errorf("duplicate function %q", name)
		}
		c.functions[name] = host.New(fn)
		return nil
	}
}

// Box serializes operations on one shared, trusted runtime.
type Box struct {
	engine      *engine.Engine
	store       *storage.Store
	closing     atomic.Bool
	cancelTools context.CancelFunc
	closeOnce   sync.Once
	closeErr    error
}

// Open starts a Box. ctx controls the runtime lifetime. Always call Close.
func Open(ctx context.Context, options ...Option) (*Box, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg := config{functions: make(map[string]host.Function), handlers: make(map[string]host.Function)}
	if err := Options(options...)(&cfg); err != nil {
		return nil, err
	}
	src, err := guest.Source()
	if err != nil {
		return nil, err
	}
	toolCtx, cancelTools := context.WithCancel(ctx)
	b := &Box{cancelTools: cancelTools}
	var current context.Context // accessed only on the event loop
	opts := engine.Options{Modules: guest.Modules,
		OnRequest: func(ctx context.Context) { current = ctx },
		Setup: func(loop *eventloop.Loop) map[string]any {
			return map[string]any{"hostTool": host.Bind(loop, func() context.Context { return toolCtx }, cfg.handlers), "hostCall": host.Bind(loop, func() context.Context { return current }, cfg.functions)}
		}}
	if p := cfg.provider; p != nil && p.Kind == "openai" {
		path := "/chat/completions"
		if p.API == "responses" {
			path = "/responses"
		}
		opts.Web.Client = &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		if cfg.httpPolicy != nil {
			opts.Web.Client.Transport = *cfg.httpPolicy
		}
		opts.Web.Allow = func(r *http.Request) error {
			if r.Method != http.MethodPost || r.URL.String() != p.BaseURL+path || r.Host != r.URL.Host {
				return errors.New("only the configured model endpoint is available")
			}
			r.Header.Del("Authorization")
			if p.APIKey != "" {
				r.Header.Set("Authorization", "Bearer "+p.APIKey)
			}
			return nil
		}
	}
	if cfg.path != nil {
		b.store, err = storage.Open(ctx, *cfg.path)
		if err != nil {
			cancelTools()
			return nil, err
		}
		opts.Globals = map[string]any{"hostSQL": moejs.NativeFunc(b.store.SQL)}
	}
	b.engine, err = engine.Open(ctx, src, opts)
	if err == nil {
		err = b.engine.Call(ctx, map[string]any{"method": "open", "provider": cfg.provider, "sqlite": b.store != nil, "tools": cfg.tools}, nil)
	}
	if err != nil {
		cancelTools()
		if b.engine != nil {
			b.engine.Close()
		}
		if b.store != nil {
			b.store.Close()
		}
		return nil, fmt.Errorf("open pibox: %w", err)
	}
	return b, nil
}

// Close asks the harness to shut down, then releases the engine and storage.
// If a script blocks shutdown for five seconds, Close interrupts the engine.
func (b *Box) Close() error {
	b.closeOnce.Do(func() {
		b.closing.Store(true)
		b.cancelTools()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		b.closeErr = b.engine.Call(ctx, map[string]string{"method": "close"}, nil)
		b.engine.Close()
		if b.store != nil {
			b.closeErr = errors.Join(b.closeErr, b.store.Close())
		}
	})
	return b.closeErr
}

type runConfig struct{ input any }

// RunOption configures an individual script execution.
type RunOption func(*runConfig)

// WithInput passes a JSON-compatible value to the script's default export.
func WithInput(input any) RunOption { return func(c *runConfig) { c.input = input } }

// Run evaluates a fresh ES module and awaits its default export (pi, input).
// Canceling an active execution stops the entire Box; close it and open a new one.
func (b *Box) Run(ctx context.Context, source string, options ...RunOption) (any, error) {
	return b.run(ctx, "script.js", source, options)
}

// RunFile reads a JS or .ts entry point. Only embedded modules can be imported.
func (b *Box) RunFile(ctx context.Context, path string, options ...RunOption) (any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return b.run(ctx, path, string(data), options)
}

func (b *Box) run(ctx context.Context, name, source string, options []RunOption) (any, error) {
	if b.closing.Load() {
		return nil, errors.New("pibox closed")
	}
	var cfg runConfig
	for _, o := range options {
		o(&cfg)
	}
	var value any
	err := b.engine.Run(ctx, name, source, cfg.input, &value)
	return value, err
}
