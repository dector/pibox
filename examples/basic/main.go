// Run from the repository root with go run ./examples/basic.
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/dector/pibox"
	"github.com/dector/pibox/provider"
)

func main() {
	ctx := context.Background()
	box, err := pibox.Open(ctx,
		pibox.WithProvider(provider.Fake("Paris.")),
		pibox.WithFunction("format", func(_ context.Context, s string) (string, error) { return "Answer: " + s, nil }),
	)
	if err != nil {
		log.Fatal(err)
	}
	defer box.Close()
	value, err := box.RunFile(ctx, "examples/basic/ask.ts", pibox.WithInput("What is the capital of France?"))
	if err != nil {
		panic(err)
	}
	fmt.Println(value)
}
