package engine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
)

func open(t *testing.T, ctx context.Context, bundle string, opts Options) *Engine {
	t.Helper()
	e, err := Open(ctx, bundle, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e
}

func TestRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	e := open(t, ctx, `
 import {next} from 'counter';
 crypto.getRandomValues(new Uint8Array(8));
 new FinalizationRegistry(()=>{}).register({}, 1);
 if ({} instanceof FormData || typeof console.log !== 'function') throw Error('boot');
 export async function call(req,complete){
   try {
     if (req.method !== 'run') throw Error('method');
     const m = await import(req.module);
     complete(JSON.stringify({value: [next(), await m.run(req.input)]}));
   } catch(e) { complete(JSON.stringify({error:String(e)})); }
 }`, Options{
		Globals: map[string]any{"start": 2},
		Setup:   func(*eventloop.Loop) map[string]any { return map[string]any{"step": 3} },
		Modules: map[string]string{"counter": `let n=start; export function next(){ return n+=step }`},
	})
	for _, tc := range []struct {
		source string
		want   []int
	}{
		{`import {next} from 'counter'; export function run(x:number){return x+next()}`, []int{5, 12}},
		{`export const run = (x:number) => x*2`, []int{11, 8}},
	} {
		var got []int
		if err := e.Run(ctx, "job.ts", tc.source, 4, &got); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("got %v, want %v", got, tc.want)
		}
	}
	if err := e.Run(ctx, "bad.js", `import 'missing'`, nil, nil); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatal(err)
	}
}

func TestSerialize(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	e := open(t, ctx, `let busy=false; export function call(req,done){
 if(busy) throw Error('overlap'); busy=true;
 setTimeout(()=>{ busy=false; done(JSON.stringify({value:req.id})); },1);
 }`, Options{})
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			var got int
			if err := e.Call(ctx, map[string]int{"id": i}, &got); err != nil || got != i {
				t.Errorf("%d: got %d, %v", i, got, err)
			}
		})
	}
	wg.Wait()
}

func TestFailures(t *testing.T) {
	ctx := t.Context()
	if e, err := Open(ctx, "export const call=1", Options{}); err == nil {
		e.Close()
		t.Fatal("accepted non-callable export")
	}
	for _, body := range []string{`done({})`, `done('not json')`, `done('{}');done('{}')`, `done('{}');throw Error('failed')`, `done('{"error":"failed"}')`} {
		t.Run(body, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			e := open(t, ctx, `export function call(req,done){`+body+`}`, Options{})
			if err := e.Call(ctx, nil, nil); err == nil || ctx.Err() != nil {
				t.Fatalf("unexpected result %v", err)
			}
		})
	}
}

func TestInterrupt(t *testing.T) {
	for _, mode := range []string{"call", "lifetime", "close"} {
		t.Run(mode, func(t *testing.T) {
			lifetime, stop := context.WithCancel(t.Context())
			defer stop()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started := make(chan struct{})
			signal := func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
				close(started)
				return moejs.Undefined(), nil
			}
			e := open(t, lifetime, `export function call(){started();while(true){}}`, Options{
				Globals: map[string]any{"started": moejs.NativeFunc(signal)},
			})
			result := make(chan error, 1)
			go func() { result <- e.Call(ctx, nil, nil) }()
			select {
			case <-started:
			case err := <-result:
				t.Fatal(err)
			case <-time.After(5 * time.Second):
				t.Fatal("not started")
			}
			queued, abort := context.WithCancel(t.Context())
			abort()
			if err := e.Call(queued, nil, nil); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			want := context.Canceled
			switch mode {
			case "call":
				cancel()
			case "lifetime":
				stop()
			case "close":
				want = errClosed
				go e.Close()
			}
			select {
			case err := <-result:
				if !errors.Is(err, want) {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("call blocked")
			}
			select {
			case <-e.done:
			case <-time.After(5 * time.Second):
				t.Fatal("engine still running")
			}
			if err := e.Call(t.Context(), nil, nil); err == nil {
				t.Fatal("engine restarted")
			}
		})
	}
}

func TestSubscriptionDetachesDuringCall(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	e := open(t, ctx, `
 let send, finish;
 export function call(method, complete, notify) {
   if (method === 'attach') {
     send = notify;
     complete('{"value":1}');
     return () => finish('{"value":3}');
   }
   finish = complete;
   send('2');
 }`, Options{})
	watch, stop := context.WithCancel(ctx)
	defer stop()
	var initial, final int
	update := make(chan string, 1)
	if err := e.Subscribe(watch, "attach", &initial, func(s string) { update <- s; stop() }); err != nil || initial != 1 {
		t.Fatal(initial, err)
	}
	if err := e.Call(ctx, "run", &final); err != nil || final != 3 {
		t.Fatal(final, err)
	}
	if got := <-update; got != "2" {
		t.Fatal(got)
	}
}
