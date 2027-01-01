// Package host exposes typed Go functions to JavaScript through a JSON bridge.
package host

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
)

// Function is a registered host operation. Calls may run concurrently.
type Function struct {
	call func(context.Context, string) (any, error)
}

// New adapts fn using encoding/json for its input and result.
func New[I, O any](fn func(context.Context, I) (O, error)) Function {
	return Function{call: func(ctx context.Context, input string) (any, error) {
		var in I
		if err := json.Unmarshal([]byte(input), &in); err != nil {
			return nil, fmt.Errorf("invalid host input: %w", err)
		}
		return fn(ctx, in)
	}}
}

// Bind snapshots functions and returns hostCall(name, jsonInput). Its promise
// resolves to a JSON string with exactly one field: value or error.
func Bind(loop *eventloop.Loop, current func() context.Context, functions map[string]Function) moejs.NativeFunc {
	registry := maps.Clone(functions)
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		promise, settle := loop.NewPromise()
		resolve := func(result string) {
			settle(func(*moejs.Runtime) (moejs.Value, error) {
				return moejs.String(result), nil
			})
		}
		if len(args) != 2 || !args[0].IsString() || !args[1].IsString() {
			resolve(failure("hostCall expects two string arguments"))
			return promise, nil
		}
		fn := registry[args[0].String()]
		if fn.call == nil {
			resolve(failure("unknown host function"))
			return promise, nil
		}
		// Only the loop can read the active request and guest values.
		ctx := requestContext(current)
		if ctx == nil {
			resolve(failure("no active host request"))
			return promise, nil
		}
		input := args[1].String()
		go func() { resolve(fn.invoke(ctx, input)) }()
		return promise, nil
	}
}

func requestContext(current func() context.Context) context.Context {
	defer func() { recover() }()
	return current()
}

func (fn Function) invoke(ctx context.Context, input string) (result string) {
	defer func() {
		if recover() != nil {
			result = failure("host function panicked")
		}
	}()
	value, err := fn.call(ctx, input)
	if err != nil {
		return failure(err.Error())
	}
	data, err := json.Marshal(struct {
		Value any `json:"value"`
	}{value})
	if err != nil {
		return failure("cannot encode host result: " + err.Error())
	}
	return string(data)
}

func failure(message string) string {
	data, _ := json.Marshal(struct {
		Error string `json:"error"`
	}{message})
	return string(data)
}
