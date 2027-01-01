package integration_test

import (
	"context"
	"github.com/dector/pibox"
	"github.com/dector/pibox/provider"
	"os"
	"path/filepath"
	"testing"
)

func TestScript(t *testing.T) {
	ctx := t.Context()
	box, err := pibox.Open(ctx, pibox.WithProvider(provider.Fake("Paris.")), pibox.WithFunction("double", func(ctx context.Context, x int) (int, error) { return x * 2, ctx.Err() }))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := box.Close(); err != nil {
			t.Error(err)
		}
	}()
	got, err := box.Run(ctx, `import {Harness} from '@earendil-works/pi-durable';
 export default async function(pi,n){
 if(typeof Harness.open !== 'function' || !(await pi.harness()))throw Error('wrong harness');
 const a=await pi.agent({id:'guide',instructions:'Be concise.'});
 return await a.ask('France?') + await pi.host.double(n)
 }`, pibox.WithInput(21))
	if err != nil || got != "Paris.42" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestSQLiteReopen(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "agents.db")
	for _, response := range []string{"first", "second"} {
		b, err := pibox.Open(ctx, pibox.WithSQLite(path), pibox.WithProvider(provider.Fake(response)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := b.Run(ctx, `export default async pi => (await pi.agent({id:"reviewer"})).ask("Hello",{requestId:"same"})`)
		if e := b.Close(); e != nil {
			t.Fatal(e)
		}
		if err != nil || got != "first" {
			t.Fatalf("got %v, %v", got, err)
		}
	}
}

func TestModelFreeScript(t *testing.T) {
	ctx := t.Context()
	b, err := pibox.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	file := filepath.Join(t.TempDir(), "script.ts")
	if err := os.WriteFile(file, []byte(`export default (_:unknown,n:number) => n*2`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := b.RunFile(ctx, file, pibox.WithInput(21))
	if err != nil || got != float64(42) {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := b.Run(ctx, `export default pi=>pi.agent()`); err == nil {
		t.Fatal("expected missing provider error")
	}
}

func TestGoAgent(t *testing.T) {
	ctx := t.Context()
	b, err := pibox.Open(ctx, pibox.WithProvider(provider.Fake("first", "second")))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	a, err := b.Agent(ctx, "guide", pibox.AgentConfig{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.Submit(ctx, pibox.Input{Content: "Hello", RequestID: "one"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.Wait(ctx)
	if err != nil || result.ID != s.ID() || result.ConversationID != a.ID() || result.RequestID != "one" || result.Status != "done" || result.Answer == 0 {
		t.Fatalf("got %+v, %v", result, err)
	}
	got, err := b.Run(ctx, `export default async pi => (await pi.agent({id:"guide"})).ask("Hello",{requestId:"one"})`)
	if err != nil || got != "first" {
		t.Fatalf("got %v, %v", got, err)
	}
	text, err := a.Ask(ctx, "Next")
	if err != nil || text != "second" {
		t.Fatalf("got %q, %v", text, err)
	}
}
