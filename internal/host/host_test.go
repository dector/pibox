package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"

	"github.com/dector/pibox/internal/host"
)

func run(t *testing.T, current func() context.Context, functions map[string]host.Function, source string) []string {
	t.Helper()
	rt := moejs.NewRuntime(moejs.Options{})
	loop, err := eventloop.New(rt, eventloop.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.SetGlobal("hostCall", host.Bind(loop, current, functions)); err != nil {
		t.Fatal(err)
	}
	var results []string
	record := moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		if len(args) != 1 || !args[0].IsString() {
			return moejs.Undefined(), errors.New("expected JSON string")
		}
		results = append(results, args[0].String())
		return moejs.Undefined(), nil
	})
	if err := rt.SetGlobal("record", record); err != nil {
		t.Fatal(err)
	}
	script, err := moejs.CompileScript("test.js", `(async () => {`+source+`})()`)
	if err != nil {
		t.Fatal(err)
	}
	if err := loop.Run(func(rt *moejs.Runtime) error {
		_, err := rt.RunScript(script)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return results
}

func TestConcurrentCallsCaptureRequest(t *testing.T) {
	type key struct{}
	type input struct {
		N int `json:"n"`
	}
	type output struct {
		Sum int `json:"sum"`
	}
	second := make(chan struct{})
	request := 0
	current := func() context.Context {
		request++
		if request == 2 {
			close(second)
		}
		return context.WithValue(t.Context(), key{}, request)
	}
	add := host.New(func(ctx context.Context, in input) (output, error) {
		// The loop must be free to start the second call before the first returns.
		select {
		case <-second:
			return output{ctx.Value(key{}).(int) + in.N}, nil
		case <-time.After(2 * time.Second):
			return output{}, errors.New("blocked loop")
		}
	})
	got := run(t, current, map[string]host.Function{"add": add}, `
 const first = hostCall("add", JSON.stringify({n:10}));
 const next = hostCall("add", JSON.stringify({n:20}));
 record(await first);
 record(await next);`)
	if !slices.Equal(got, []string{`{"value":{"sum":11}}`, `{"value":{"sum":22}}`}) {
		t.Fatalf("results: %q", got)
	}
}

func TestHostResults(t *testing.T) {
	fn := host.New(func(_ context.Context, n int) (any, error) {
		switch n {
		case 1:
			return 42, errors.New("bad \"input\"\n")
		case 2:
			panic("private details")
		case 3:
			return make(chan int), nil
		case 4:
			return false, nil
		default:
			return nil, nil
		}
	})
	got := run(t, t.Context, map[string]host.Function{"fn": fn}, `
 for (let i=0; i<5; i++) record(await hostCall("fn", JSON.stringify(i)));`)
	if len(got) != 5 || got[0] != `{"value":null}` || got[1] != `{"error":"bad \"input\"\n"}` || got[2] != `{"error":"host function panicked"}` || got[4] != `{"value":false}` {
		t.Fatalf("results: %q", got)
	}
	requireError(t, got[3])
}

func requireError(t *testing.T, result string) {
	t.Helper()
	var fields map[string]string
	if err := json.Unmarshal([]byte(result), &fields); err != nil || len(fields) != 1 || fields["error"] == "" {
		t.Fatalf("expected error envelope, got %q", result)
	}
}

func TestInvalidCalls(t *testing.T) {
	fn := host.New(func(context.Context, int) (int, error) { t.Error("unexpected invocation"); return 0, nil })
	functions := map[string]host.Function{"fn": fn, "zero": {}}
	got := run(t, t.Context, functions, `
 const trap = {toString(){ throw Error("coerced argument"); }};
 for (const args of [[], ["fn"], ["fn","1",2], [trap,"1"], ["fn",trap],
   ["missing","1"], ["zero","1"], ["fn","{"], ["fn","true"], ["fn","1 2"]]) {
   record(await hostCall(...args));
 }`)
	if len(got) != 10 {
		t.Fatalf("results: %q", got)
	}
	for _, result := range got {
		requireError(t, result)
	}
	for _, current := range []func() context.Context{func() context.Context { return nil }, func() context.Context { panic("no request") }} {
		got := run(t, current, functions, `record(await hostCall("fn","1"))`)
		if len(got) != 1 {
			t.Fatalf("results: %q", got)
		}
		requireError(t, got[0])
	}
}
