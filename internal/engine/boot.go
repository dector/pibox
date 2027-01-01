package engine

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
)

func boot(loop *eventloop.Loop, opts Options) error {
	rt := loop.Runtime()
	report := func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		if len(args) == 1 {
			fmt.Fprintln(os.Stderr, args[0].String())
		}
		return moejs.Undefined(), nil
	}
	globals := map[string]any{
		"hostRandomHex": moejs.NativeFunc(randomHex),
		"hostReport":    moejs.NativeFunc(report),
	}
	var setup map[string]any
	if opts.Setup != nil {
		setup = opts.Setup(loop)
	}
	for _, group := range []map[string]any{globals, opts.Globals, setup} {
		for name, v := range group {
			if err := rt.SetGlobal(name, v); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	script, err := moejs.CompileScript("boot.js", `
 globalThis.FinalizationRegistry ??= class { register() {} unregister() { return false; } };
 globalThis.FormData ??= class { constructor() { throw new Error("multipart is not supported"); } };
 globalThis.crypto ??= { getRandomValues(bytes) {
   const hex = hostRandomHex(bytes.byteLength);
   const view = new Uint8Array(bytes.buffer, bytes.byteOffset, bytes.byteLength);
   for (let i = 0; i < view.length; i++) view[i] = parseInt(hex.slice(i*2, i*2+2), 16);
   return bytes;
 } };
 {
   const log = (...args) => hostReport(args.map(String).join(" "));
   globalThis.console ??= {log, info: log, warn: log, error: log, debug: log};
 }
 `)
	if err != nil {
		return err
	}
	_, err = rt.RunScript(script)
	return err
}

func randomHex(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	if len(args) != 1 {
		return moejs.Undefined(), errors.New("expected byte count")
	}
	n, ok := args[0].IsInt32()
	if !ok || n < 0 || n > 65536 {
		return moejs.Undefined(), errors.New("invalid byte count")
	}
	b := make([]byte, n)
	rand.Read(b)
	return moejs.String(hex.EncodeToString(b)), nil
}
