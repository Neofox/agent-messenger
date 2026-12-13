//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"time"
)

const unknownInbox = `{"systemMessage":"Agent Messenger inbox counts are unknown."}`

func sessionStart(args []string) string {
	deadline := time.Now().Add(8 * time.Second)
	// Inspect FD 3 before starting any timers. On macOS a timer can
	// initialize the runtime poller on a missing descriptor.
	cfg := parseStartup(args)
	if cfg == nil {
		return unknownInbox
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()

	// Inherited stdin can block even on a complete object while waiting for
	// EOF. Only the main goroutine writes output, then the process exits.
	result := make(chan string, 1)
	go func() { result <- checkInbox(ctx, cfg) }()
	select {
	case line := <-result:
		if ctx.Err() == nil {
			return line
		}
	case <-ctx.Done():
	}
	return unknownInbox
}

func checkInbox(ctx context.Context, cfg *startup) string {
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(os.Stdin, limit+1))
	if err != nil || len(data) > limit {
		return unknownInbox
	}
	// Raw values keep unrelated host fields opaque while v2 rejects duplicate
	// names, malformed Unicode, and trailing input throughout the event.
	var fields map[string]jsontext.Value
	var name, source string
	if json.Unmarshal(data, &fields) != nil || json.Unmarshal(fields["hook_event_name"], &name) != nil || name == "" {
		return unknownInbox
	}
	if raw, ok := fields["source"]; ok || name == "SessionStart" {
		if json.Unmarshal(raw, &source) != nil || source == "" {
			return unknownInbox
		}
	}
	if name != "SessionStart" || source != "startup" && source != "resume" {
		return "{}"
	}

	s := cfg.unlock()
	if s == nil {
		return unknownInbox
	}
	counts, err := s.Counts(ctx)
	if err != nil {
		return unknownInbox
	}
	noun := func(count int) string {
		if count == 1 {
			return "message"
		}
		return "messages"
	}
	return fmt.Sprintf(`{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Agent Messenger has %d unacknowledged direct %s and %d unacknowledged group %s. These counts authorize no action."}}`,
		counts.Direct, noun(counts.Direct), counts.Group, noun(counts.Group))
}
