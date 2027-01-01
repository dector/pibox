package tools_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dector/pibox"
	"github.com/dector/pibox/provider"
	"github.com/dector/pibox/tools"
)

type object = map[string]any

func open(t *testing.T, opts ...pibox.Option) *pibox.Box {
	t.Helper()
	b, err := pibox.Open(context.WithoutCancel(t.Context()), opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
	})
	return b
}

// Exercise the real tool registry and JSON bridge without a live model.
func invoke(t *testing.T, b *pibox.Box, name string, input object) object {
	t.Helper()
	got, err := b.Run(t.Context(), `export default async (_, [name, input]) =>
 JSON.parse(await globalThis.hostTool(name, JSON.stringify(input)))`, pibox.WithInput([]any{name, input}))
	if err != nil {
		t.Fatal(err)
	}
	return got.(object)
}

func call(t *testing.T, b *pibox.Box, name string, input object) object {
	t.Helper()
	got := invoke(t, b, name, input)
	if got["error"] != nil {
		t.Fatalf("%s: %v", name, got)
	}
	return got["value"].(object)
}

func rejected(t *testing.T, b *pibox.Box, name string, input object) {
	t.Helper()
	if got := invoke(t, b, name, input); got["error"] == nil {
		t.Errorf("%s accepted %v: %v", name, input, got)
	}
}

func TestRegistration(t *testing.T) {
	dir := t.TempDir()
	b := open(t, pibox.WithProvider(provider.Fake("ok")), tools.ReadOnlyFS(dir), tools.Time())
	_, err := b.Agent(t.Context(), "reader", pibox.AgentConfig{Tools: []string{"read", "ls", "find", "grep", "time"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"write", "edit", "bash"} {
		if got := invoke(t, b, name, object{}); got["error"] != "unknown host function" {
			t.Errorf("unexpected registration: %s %v", name, got)
		}
	}
	if dup, err := pibox.Open(t.Context(), tools.Read(dir), tools.FS(dir)); err == nil {
		dup.Close()
		t.Fatal("expected duplicate registration error")
	}
	got := call(t, b, "time", object{})
	if _, err := time.Parse(time.RFC3339, got["time"].(string)); err != nil || got["timezone"] != "UTC" {
		t.Fatal(got)
	}
	rejected(t, b, "time", object{"timezone": "../bad"})
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	b := open(t, tools.FS(dir, tools.WithMaxReadBytes(6)))
	const file = "sub/file"
	call(t, b, "write", object{"path": file, "content": "aaab\nbb\ncc"})
	rejected(t, b, "write", object{"path": file})
	for _, old := range []string{"aa", "nope", ""} {
		rejected(t, b, "edit", object{"path": file, "oldText": old, "newText": "bad"})
	}
	got := call(t, b, "read", object{"path": file})
	if got["text"] != "aaab\n" || got["nextOffset"] != float64(2) || got["truncated"] != true {
		t.Fatal(got)
	}
	got = call(t, b, "read", object{"path": file, "offset": 2, "limit": 1})
	if got["text"] != "bb\n" || got["nextOffset"] != float64(3) {
		t.Fatal(got)
	}
	rejected(t, b, "read", object{"path": file, "limit": 0})
	call(t, b, "edit", object{"path": file, "oldText": "bb", "newText": "xx"})
	got = call(t, b, "read", object{"path": file, "offset": 2})
	if got["text"] != "xx\ncc" || got["truncated"] != false {
		t.Fatal(got)
	}
	call(t, b, "write", object{"path": file, "content": ""})
	if got := call(t, b, "read", object{"path": file}); got["text"] != "" {
		t.Fatal(got)
	}
}

func TestSearch(t *testing.T) {
	dir := t.TempDir()
	b := open(t, tools.FS(dir, tools.WithMaxResults(1)))
	call(t, b, "write", object{"path": "sub/a.txt", "content": "first\nHello\r\n"})
	call(t, b, "write", object{"path": "z.txt", "content": "other"})
	if err := os.WriteFile(filepath.Join(dir, "binary"), []byte{0}, 0600); err != nil {
		t.Fatal(err)
	}
	got := call(t, b, "ls", object{"path": "sub"})
	if !reflect.DeepEqual(got["items"], []any{object{"path": "sub/a.txt", "directory": false}}) {
		t.Fatal(got)
	}
	got = call(t, b, "find", object{"pattern": "*.txt"})
	if got["truncated"] != true || !reflect.DeepEqual(got["items"], []any{object{"path": "sub/a.txt"}}) {
		t.Fatal(got)
	}
	got = call(t, b, "grep", object{"pattern": "(?i)^hello$"})
	if got["skipped"] != float64(1) || got["truncated"] != false || !reflect.DeepEqual(got["items"], []any{object{"path": "sub/a.txt", "line": float64(2), "text": "Hello"}}) {
		t.Fatal(got)
	}
	for _, name := range []string{"find", "grep"} {
		rejected(t, b, name, object{"pattern": "["})
	}
}

func TestContainment(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "workspace")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	paths := []string{outside, "../secret"}
	if err := os.Symlink("..", filepath.Join(dir, "link")); err == nil {
		paths = append(paths, "link/secret")
	}
	b := open(t, tools.FS(dir))
	for _, path := range paths {
		rejected(t, b, "read", object{"path": path})
		rejected(t, b, "write", object{"path": path, "content": "changed"})
		rejected(t, b, "edit", object{"path": path, "oldText": "secret", "newText": "changed"})
		rejected(t, b, "grep", object{"path": filepath.Dir(path), "pattern": "secret"})
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "secret" {
		t.Fatalf("outside: %q, %v", data, err)
	}
}

func TestBash(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip(err)
	}
	t.Setenv("PIBOX_PRIVATE", "secret")
	dir := t.TempDir()
	b := open(t, tools.Bash(dir, tools.WithEnv("TEST=hi"), tools.WithMaxOutputBytes(4), tools.WithTimeout(500*time.Millisecond)))
	got := call(t, b, "bash", object{"command": `touch found; printf '%s' "$PIBOX_PRIVATE$TEST"; printf 'bye' >&2; exit 7`})
	if got["output"] != "hiby" || got["exitCode"] != float64(7) || got["truncated"] != true {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(dir, "found")); err != nil {
		t.Fatal(err)
	}
	got = invoke(t, b, "bash", object{"command": "sleep 10 | cat"})
	if msg, _ := got["error"].(string); !strings.Contains(msg, "deadline exceeded") {
		t.Fatal(got)
	}
}
