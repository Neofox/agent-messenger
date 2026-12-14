//go:build (linux && !android) || (darwin && !ios)

// Package runner watches one terminal's inbox under an explicit, per-run policy.
package runner

import (
	"context"
	"errors"
	"io"
	"time"

	"agent-messenger/internal/agentclient"
	"agent-messenger/internal/clientapi"
)

// Config pins the scope and budget of one foreground run. Only notify can
// run without a limit. Reply publishes answers. Task requires a completion
// key to publish a result.
type Config struct {
	Mode, ThreadID, TaskID, CompleteKey string
	Limit, MaxDepth                     int
}

func (c Config) Valid() bool {
	if c.Mode != "reply" && c.MaxDepth != 0 {
		return false
	}
	switch c.Mode {
	case "notify":
		return c.ThreadID == "" && c.TaskID == "" && c.CompleteKey == "" && c.Limit >= 0 && c.Limit <= 100
	case "draft":
		return clientapi.ValidID(c.ThreadID) && c.TaskID == "" && c.CompleteKey == "" && c.Limit > 0 && c.Limit <= 100
	case "reply":
		return clientapi.ValidID(c.ThreadID) && c.TaskID == "" && c.CompleteKey == "" && c.Limit > 0 && c.Limit <= 10 &&
			c.MaxDepth > 0 && c.MaxDepth <= clientapi.MaxReplyDepth
	case "task":
		return clientapi.ValidID(c.ThreadID) && clientapi.ValidID(c.TaskID) && c.Limit == 1 &&
			(c.CompleteKey == "" || clientapi.ValidRetryKey(c.CompleteKey))
	}
	return false
}

func (c Config) publishes() bool {
	return c.Mode == "reply" || c.CompleteKey != ""
}

func (c Config) request(id, after string) clientapi.RunnerRequest {
	return clientapi.RunnerRequest{ThreadID: c.ThreadID, Mode: c.Mode, ID: id, After: after, MaxDepth: c.MaxDepth}
}

// Client exposes only the grants used by the runner, with no acknowledgement
// or general message-send operation.
type Client interface {
	Wait(context.Context, string) (agentclient.Signal, error)
	Counts(context.Context) (agentclient.Counts, error)
	RunnerItem(context.Context, clientapi.RunnerRequest) (clientapi.RunnerItem, error)
	CheckSend(context.Context) error
	Reply(ctx context.Context, threadID, sourceID, text string, maxDepth int) (string, error)
	Complete(ctx context.Context, threadID, taskID, retryKey, text string) (string, error)
}

// Turn receives untrusted text, never the cursor, source IDs or credentials.
// An empty result without an error signals refusal. It must honor cancellation.
type Turn func(ctx context.Context, mode, body string) (text string, err error)

var (
	errPolicy         = errors.New("invalid runner configuration")
	errAccess         = errors.New("runner access unavailable")
	errChanging       = errors.New("inbox changed during count")
	errTurn           = errors.New("model failed")
	errOutput         = errors.New("output failed")
	errTaskUnknown    = errors.New("completion status unknown")
	errTaskPublished  = errors.New("task completed but output failed")
	errReplyUnknown   = errors.New("reply status unknown")
	errReplyPublished = errors.New("reply sent but output failed")
)

// Run writes one terminal-safe JSON line per notification or model turn.
// Only fixed public errors may cross the CLI boundary.
func Run(ctx context.Context, cfg Config, client Client, turn Turn, out io.Writer) error {
	if !cfg.Valid() || client == nil || out == nil || cfg.Mode != "notify" && turn == nil {
		return errPolicy
	}
	var after string
	seen := map[string]bool{}
	var last snapshot
	for n := 0; cfg.Limit == 0 || n < cfg.Limit; {
		snap, err := next(ctx, cfg, client, last, after)
		if err != nil {
			return err
		}
		if cfg.Mode == "notify" {
			notify := snap.notifies(last)
			last = snap
			if !notify {
				continue
			}
			if err := writeLine(ctx, out, snap.counts); err != nil {
				return err
			}
		} else {
			item := snap.item
			if cfg.Mode != "task" && item == (clientapi.RunnerItem{}) {
				last.cursor = snap.cursor
				continue
			}
			if seen[item.ID] {
				return errAccess
			}
			if err := process(ctx, cfg, client, item, turn, out); err != nil {
				return err
			}
			// Drain the next committed item immediately, even when no
			// cursor change occurred during the preceding turn.
			seen[item.ID] = true
			after, last.cursor = item.ID, ""
		}
		n++
	}
	return nil
}

type snapshot struct {
	cursor string
	counts agentclient.Counts
	item   clientapi.RunnerItem
}

// Reconcile on idle timeouts too. Totals can move independently of the
// cursor and replacements can leave totals unchanged.
func (s snapshot) notifies(last snapshot) bool {
	return s.counts != (agentclient.Counts{}) && (s.counts != last.counts || s.cursor != last.cursor)
}

// Bracket changed totals with matching signals. A delivery between Wait
// and Counts must not be charged to both the old and the new cursor.
// Recount once immediately, then back off during sustained changes.
func notification(ctx context.Context, client Client, sig agentclient.Signal, last snapshot) (snapshot, error) {
	for range 2 {
		counts, err := client.Counts(ctx)
		if err != nil {
			return snapshot{}, err
		}
		if counts.Direct < 0 || counts.Group < 0 {
			return snapshot{}, errAccess
		}
		snap := snapshot{cursor: sig.Cursor, counts: counts}
		if !snap.notifies(last) {
			return snap, nil
		}
		confirm, err := client.Wait(ctx, "")
		if err != nil {
			return snapshot{}, err
		}
		if !clientapi.ValidToken(confirm.Cursor) {
			return snapshot{}, errAccess
		}
		if confirm == sig && confirm.Pending {
			return snap, nil
		}
		sig = confirm
	}
	return snapshot{}, errChanging
}

// Back off on idle transport outages or repeated inbox changes. The server
// bounds unchanged waits. Never retry a denial or a malformed reply.
func next(ctx context.Context, cfg Config, client Client, last snapshot, after string) (snapshot, error) {
	cursor := last.cursor
	for delay := time.Second; ctx.Err() == nil; delay = min(2*delay, 30*time.Second) {
		sig, err := client.Wait(ctx, cursor)
		snap := snapshot{cursor: sig.Cursor}
		if err == nil {
			if !clientapi.ValidToken(sig.Cursor) {
				return snapshot{}, errAccess
			}
			if cfg.Mode == "notify" {
				snap, err = notification(ctx, client, sig, last)
			} else {
				snap.item, err = client.RunnerItem(ctx, cfg.request(cfg.TaskID, after))
			}
		}
		// An interrupted long poll can return a transport or access
		// error. Preserve the caller's cancellation in either case.
		if err == nil || ctx.Err() != nil {
			return snap, ctx.Err()
		}
		if err == errChanging {
			cursor = ""
		} else if cfg.Mode == "task" || !agentclient.IsTransient(err) {
			return snapshot{}, errAccess
		}
		select {
		case <-ctx.Done():
			return snapshot{}, ctx.Err()
		case <-time.After(delay):
		}
	}
	return snapshot{}, ctx.Err()
}

type result struct {
	Mode      string `json:"mode"`
	ThreadID  string `json:"threadId"`
	ID        string `json:"id"`
	Text      string `json:"text,omitempty"`
	Refused   bool   `json:"refused,omitzero"`
	ReceiptID string `json:"receiptId,omitempty"`
}

func process(ctx context.Context, cfg Config, client Client, item clientapi.RunnerItem, turn Turn, out io.Writer) error {
	if item.ThreadID != cfg.ThreadID || !clientapi.ValidID(item.ID) || !clientapi.ValidText(item.Body) {
		return errAccess
	}
	if cfg.Mode == "task" {
		deadline, err := time.Parse(time.RFC3339, item.Deadline)
		if item.ID != cfg.TaskID || err != nil || deadline.UTC().Format(time.RFC3339) != item.Deadline || !time.Now().Before(deadline) {
			return errAccess
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	} else if item.Deadline != "" {
		return errAccess
	}
	if cfg.publishes() && client.CheckSend(ctx) != nil {
		return errAccess
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	text, err := monitoredTurn(ctx, cfg, client, item, turn)
	if err != nil {
		return err
	}
	if text != "" && !clientapi.ValidText(text) {
		return errTurn
	}
	if err := recheck(ctx, cfg, client, item); err != nil {
		return err
	}
	r := result{Mode: cfg.Mode, ThreadID: item.ThreadID, ID: item.ID, Text: text, Refused: text == ""}
	if !cfg.publishes() || r.Refused {
		return writeLine(ctx, out, r)
	}

	// Make exactly one publication attempt. A missing receipt leaves the
	// outcome unknown, while a confirmed write survives an output failure.
	unknown, published := errTaskUnknown, errTaskPublished
	if cfg.Mode == "reply" {
		unknown, published = errReplyUnknown, errReplyPublished
		r.ReceiptID, err = client.Reply(ctx, cfg.ThreadID, item.ID, text, cfg.MaxDepth)
	} else {
		r.ReceiptID, err = client.Complete(ctx, cfg.ThreadID, cfg.TaskID, cfg.CompleteKey, text)
	}
	if err != nil || !clientapi.ValidID(r.ReceiptID) || r.ReceiptID == item.ID {
		return unknown
	}
	if err := writeLine(ctx, out, r); err != nil {
		return published
	}
	return nil
}

// Repeat the exact authorization check at the same interval as an idle
// dashboard wait. Keep all client calls serialized, cancel a stale model
// immediately on detection, and join it before returning to the caller.
func monitoredTurn(ctx context.Context, cfg Config, client Client, item clientapi.RunnerItem, turn Turn) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	check := time.NewTicker(3 * time.Second)
	defer check.Stop()
	done := make(chan struct{})
	var text string
	var err error
	go func() {
		defer close(done)
		if ctx.Err() == nil {
			text, err = turn(ctx, cfg.Mode, item.Body)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			<-done
			return "", ctx.Err()
		case <-check.C:
			if e := recheck(ctx, cfg, client, item); e != nil {
				cancel()
				<-done
				return "", e
			}
		case <-done:
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if err != nil {
				return "", errTurn
			}
			return text, nil
		}
	}
}

// Reauthorize the exact source. A different pending message, changed text
// or an earlier deadline invalidates the entire turn.
func recheck(ctx context.Context, cfg Config, client Client, item clientapi.RunnerItem) error {
	sig, err := client.Wait(ctx, "")
	if err != nil || !clientapi.ValidToken(sig.Cursor) {
		return errAccess
	}
	if cfg.publishes() && client.CheckSend(ctx) != nil {
		return errAccess
	}
	current, err := client.RunnerItem(ctx, cfg.request(item.ID, ""))
	if err != nil || current != item {
		return errAccess
	}
	return ctx.Err()
}

func writeLine(ctx context.Context, out io.Writer, v any) error {
	line, err := agentclient.JSONLine(v)
	if err != nil {
		return errOutput
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Inherited stdout may not support deadlines. A timed-out write is
	// terminal. The CLI exits without reusing a potentially blocked writer.
	done := make(chan bool, 1)
	go func() {
		n, err := out.Write(line)
		done <- err == nil && n == len(line)
	}()
	select {
	case ok := <-done:
		if ok {
			return nil
		}
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
	}
	return errOutput
}
