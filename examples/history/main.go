// Run from the repository root with go run ./examples/history.
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/dector/pibox"
	"github.com/dector/pibox/provider"
)

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	box, err := pibox.Open(ctx, pibox.WithProvider(provider.Fake("Paris.")))
	if err != nil {
		return err
	}
	defer box.Close()
	agent, err := box.Agent(ctx, "guide", pibox.AgentConfig{})
	if err != nil {
		return err
	}
	sub, err := agent.Submit(ctx, pibox.Input{Content: "What is the capital of France?"})
	if err != nil {
		return err
	}
	result, err := sub.Wait(ctx)
	if err != nil {
		return err
	}
	if result.Status != "done" {
		return fmt.Errorf("unanswered: %s", result.Reason)
	}
	conversation := agent.Conversation()
	answer, err := conversation.Entry(ctx, result.Answer)
	if err != nil {
		return err
	}
	fmt.Println("Answer:", answer.Text())

	// Scan only through this answer, even if another turn starts.
	query := pibox.EntryQuery{Order: "ascending", Limit: 2, MaxEntryID: answer.ID}
	for {
		page, err := conversation.Entries(ctx, query)
		if err != nil {
			return err
		}
		for _, entry := range page.Entries {
			fmt.Printf("%d %s: %q\n", entry.ID, entry.Kind, entry.Text())
		}
		if page.Next == nil {
			return nil
		}
		query.Cursor = page.Next
	}
}
