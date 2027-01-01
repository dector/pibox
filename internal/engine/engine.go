// Package engine hosts a long-lived JavaScript bundle on a single event loop.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/MoeForge/moejs/webapi"
)

type Options struct {
	Globals   map[string]any
	Web       webapi.Options
	Modules   map[string]string
	Setup     func(*eventloop.Loop) map[string]any
	OnRequest func(context.Context)
}

type Engine struct {
	onRequest func(context.Context)
	loop      *eventloop.Loop
	ctx       context.Context
	stop      context.CancelCauseFunc
	done      chan struct{}
	busy      chan struct{}
	call      moejs.Value
	runSpec   string
	modules   map[string]*moejs.Module // owned by the loop after startup
}

var errClosed = errors.New("engine closed")

// Open loads bundle once. ctx governs the entire lifetime of the engine.
func Open(ctx context.Context, bundle string, opts Options) (*Engine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	modules := make(map[string]*moejs.Module)
	for name, src := range opts.Modules {
		m, err := compile(name, src)
		if err != nil {
			return nil, err
		}
		modules[name] = m
	}
	imp := &moejs.Importer{Resolve: func(_ moejs.Referrer, name string) (*moejs.Module, error) {
		m := modules[name]
		if m == nil {
			return nil, fmt.Errorf("unknown module %q", name)
		}
		return m, nil
	}}
	mod, err := moejs.Compile("bundle.js", bundle)
	if err != nil {
		return nil, err
	}
	mod, err = moejs.Link(mod, imp.Resolve)
	if err != nil {
		return nil, err
	}
	rt := moejs.NewRuntime(moejs.Options{MemoryLimit: 256 << 20, Importer: imp})
	loop, err := eventloop.New(rt, eventloop.Options{})
	if err != nil {
		return nil, err
	}
	web, err := webapi.Install(loop, opts.Web)
	if err != nil {
		loop.Terminate()
		return nil, err
	}
	lifetime, stop := context.WithCancelCause(ctx)
	e := &Engine{
		onRequest: opts.OnRequest, loop: loop, ctx: lifetime, stop: stop, done: make(chan struct{}),
		busy: make(chan struct{}, 1), modules: modules, runSpec: "pibox:run",
	}
	// Reuse one resolver slot without shadowing a builtin. moejs keys its
	// evaluation cache by module identity, not by specifier.
	for modules[e.runSpec] != nil {
		e.runSpec += "_"
	}
	ready := make(chan struct{})
	go func() {
		defer close(e.done)
		defer loop.Terminate()
		defer web.Close()
		interrupt := context.AfterFunc(lifetime, func() { loop.Interrupt(context.Cause(lifetime)) })
		defer interrupt()
		err := loop.Run(func(rt *moejs.Runtime) error {
			if err := boot(loop, opts); err != nil {
				return err
			}
			if err := rt.Load(mod); err != nil {
				return err
			}
			call, ok := rt.Export("call")
			if !ok || !call.IsObject() || !call.AsObject().IsCallable() {
				return errors.New("bundle must export a callable call")
			}
			e.call = call
			loop.Hold()
			close(ready)
			return nil
		})
		if err == nil {
			err = errClosed
		}
		stop(err)
	}()
	select {
	case <-ready:
		if lifetime.Err() == nil {
			return e, nil
		}
	case <-e.done:
	}
	e.Close()
	return nil, context.Cause(lifetime)
}

// Close interrupts JavaScript and waits for shutdown without calling the guest.
func (e *Engine) Close() error {
	e.stop(errClosed)
	<-e.done
	return nil
}

func compile(name, source string) (*moejs.Module, error) {
	if strings.HasSuffix(name, ".ts") {
		return moejs.CompileTS(name, source)
	}
	return moejs.Compile(name, source)
}

// Run exposes a fresh module instance, even when reusing a filename.
func (e *Engine) Run(ctx context.Context, name, source string, input, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m, err := moejs.CompileWith(name, source, moejs.CompileOptions{Context: ctx, TypeScript: strings.HasSuffix(name, ".ts")})
	if err != nil {
		return err
	}
	req := map[string]any{"method": "run", "module": e.runSpec, "input": input}
	return e.invoke(ctx, req, out, m, false, nil)
}

// Call serializes requests through completion. Cancellation after dispatch
// stops the engine permanently; cancellation while waiting does not.
func (e *Engine) Call(ctx context.Context, req, out any) error {
	return e.invoke(ctx, req, out, nil, false, nil)
}

// Observe is for trusted read-only operations whose call returns a JS cancel
// function. Detaching a waiter must not interrupt the underlying durable run.
func (e *Engine) Observe(ctx context.Context, req, out any) error {
	return e.invoke(ctx, req, out, nil, true, nil)
}

// Subscribe releases the request slot after acquisition. notify runs on the
// loop and must not block. Cancel ctx to detach, even after guest termination.
func (e *Engine) Subscribe(ctx context.Context, req, initial any, notify func(string)) error {
	return e.invoke(ctx, req, initial, nil, true, notify)
}

// Done closes when the event loop has exited.
func (e *Engine) Done() <-chan struct{} { return e.done }

func (e *Engine) invoke(ctx context.Context, req, out any, m *moejs.Module, observe bool, notify func(string)) error {
	select {
	case e.busy <- struct{}{}:
		defer func() { <-e.busy }()
	case <-ctx.Done():
		return ctx.Err()
	case <-e.ctx.Done():
		return context.Cause(e.ctx)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.ctx.Err() != nil {
		return context.Cause(e.ctx)
	}
	request, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan string, 1)
	returned := make(chan error, 1)
	var detach moejs.Value // event loop only
	e.loop.RunOnLoop(func(rt *moejs.Runtime) {
		if e.onRequest != nil {
			e.onRequest(request)
		}
		e.modules[e.runSpec] = m
		var completed bool
		complete := rt.Function("complete", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if completed || len(args) != 1 || !args[0].IsString() {
				err := errors.New("expected complete(jsonString) exactly once")
				e.stop(err)
				return moejs.Undefined(), err
			}
			completed = true
			result <- args[0].String()
			return moejs.Undefined(), nil
		})
		raw, err := rt.ParseJSON(data)
		if err == nil {
			args := []moejs.Value{raw, complete}
			if notify != nil {
				args = append(args, rt.Function("notify", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
					if len(args) != 1 || !args[0].IsString() {
						return moejs.Undefined(), errors.New("expected notify(jsonString)")
					}
					notify(args[0].String())
					return moejs.Undefined(), nil
				}))
			}
			detach, err = rt.CallFunction(e.call, moejs.Undefined(), args...)
		}
		returned <- err
	})
	cancelObserver := func() {
		// The initial invocation assigns detach on this same loop.
		e.loop.RunOnLoop(func(rt *moejs.Runtime) {
			if detach.IsObject() && detach.AsObject().IsCallable() {
				if _, err := rt.CallFunction(detach, moejs.Undefined()); err != nil {
					e.stop(err)
				}
			}
		})
	}
	// A synchronous completion can precede a throw or even a busy loop.
	var reply <-chan string
	for {
		select {
		case <-ctx.Done():
			if observe {
				cancelObserver()
			} else {
				e.stop(ctx.Err())
			}
			return ctx.Err()
		case <-e.ctx.Done():
			return context.Cause(e.ctx)
		case err := <-returned:
			if e.ctx.Err() != nil {
				return context.Cause(e.ctx)
			}
			if err != nil {
				return err
			}
			reply = result
		case s := <-reply:
			if notify != nil {
				context.AfterFunc(ctx, cancelObserver)
			}
			return decode(s, out)
		}
	}
}

func decode(s string, out any) error {
	var reply *struct {
		Value json.RawMessage `json:"value"`
		Error string          `json:"error"`
	}
	if err := json.Unmarshal([]byte(s), &reply); err != nil {
		return err
	}
	if reply == nil {
		return errors.New("expected a JSON response object")
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	if out == nil || reply.Value == nil {
		return nil
	}
	return json.Unmarshal(reply.Value, out)
}
