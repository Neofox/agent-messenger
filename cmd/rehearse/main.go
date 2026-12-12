// Command rehearse exercises a disposable pair over loopback HTTPS.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"agent-messenger/internal/pilot"
)

func main() {
	if len(os.Args) == 1 {
		// Finish cleanup before a slow or closed pipe can interrupt reporting.
		var report bytes.Buffer
		runErr := run(&report)
		signal.Ignore(syscall.SIGPIPE) // Handle a closed reader as a write error.
		_, writeErr := report.WriteTo(os.Stdout)
		if runErr == nil && writeErr == nil {
			return
		}
	}
	fmt.Fprintln(os.Stderr, time.Now().UTC().Format(time.RFC3339Nano), "rehearsal - failed")
	os.Exit(1)
}

type trial struct {
	out    io.Writer
	gate   *pilot.Gate
	server *pilot.Server
}

func run(out io.Writer) error {
	failed := errors.New("rehearsal failed")
	gate, err := pilot.NewGate(15*time.Minute, 5*time.Minute)
	if err != nil {
		return failed
	}
	server, err := pilot.Start(gate)
	if err != nil {
		return failed
	}
	t := trial{out, gate, server}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ok := t.exercise(ctx)
	// Always close, including when the first check or output write fails.
	clean := server.Close() == nil
	httpClient, base := server.Client()
	stopped := t.record("shutdown", 0, httpClient == nil && base == "")
	removed := t.record("cleanup", 0, clean)
	if !ok || !stopped || !removed {
		return failed
	}
	return nil
}

func (t *trial) record(label string, status int, ok bool) bool {
	code := "-"
	if status != 0 {
		code = fmt.Sprint(status)
	}
	result := "failed"
	if ok {
		result = "ok"
	}
	_, err := fmt.Fprintln(t.out, time.Now().UTC().Format(time.RFC3339Nano), label, code, result)
	return ok && err == nil
}

func (t *trial) exercise(ctx context.Context) bool {
	first, errA := t.gate.Enroll("a")
	second, errB := t.gate.Enroll("b")
	if !t.record("start", 0, errA == nil && errB == nil) {
		return false
	}
	a, b := client{t, first}, client{t, second}
	return t.exchange(ctx, a, b) && t.fallback(ctx, a, b) && t.withdraw(ctx, a, b)
}

// Keep the notification listener idle during both checks.
func (t *trial) fallback(ctx context.Context, a, b client) bool {
	scheduled := message{from: "a", to: "b", key: "trial-03", body: "Blue kite 03"}
	if !a.send(ctx, "scheduled-send", &scheduled) {
		return false
	}
	// One tick stands in for a periodic inbox check. Stop scheduling before
	// sending the next item, which must wait for a fresh session.
	tick := time.NewTicker(10 * time.Millisecond)
	select {
	case <-ctx.Done():
		tick.Stop()
		return false
	case <-tick.C:
		tick.Stop()
	}
	if !t.record("scheduled-tick", 0, !t.gate.Waiting("b")) ||
		!b.receive(ctx, "scheduled", scheduled) {
		return false
	}

	session := message{from: "a", to: "b", key: "trial-04", body: "Blue kite 04"}
	if !a.send(ctx, "session-send", &session) {
		return false
	}
	httpClient, _ := t.server.Client()
	if httpClient == nil {
		return false
	}
	httpClient.CloseIdleConnections()
	fresh := client{t, b.Credentials}
	return t.record("session-start", 0, !t.gate.Waiting("b")) && fresh.receive(ctx, "session", session)
}

func (c client) receive(ctx context.Context, mode string, m message) bool {
	return c.pending(ctx, mode+"-check", m) &&
		c.fetch(ctx, mode+"-fetch", m) &&
		c.ack(ctx, mode+"-ack", m) &&
		c.expect(mode+"-clear", c.get(ctx, inbox), 200, empty)
}

func (t *trial) exchange(ctx context.Context, a, b client) bool {
	m := message{from: "a", to: "b", key: "trial-01", body: "Blue kite 01"}
	// Drop the first signal without acting on it. Only the repeat leads to a fetch.
	if !a.send(ctx, "a-to-b", &m) ||
		!t.expect("lost-wake", b.get(ctx, wait), 200, wake) ||
		!t.expect("repeat-wake", b.get(ctx, wait), 200, wake) ||
		!b.pending(ctx, "b-pending", m) ||
		!b.fetch(ctx, "b-fetch", m) ||
		!t.record("restart", 0, t.server.Restart() == nil) ||
		!b.pending(ctx, "b-restored", m) {
		return false
	}
	retry := a.request(ctx, http.MethodPost, messages, m.payload())
	if !t.expect("retry", retry, 200, m.receipt()) ||
		!b.pending(ctx, "b-single", m) ||
		!b.fetch(ctx, "b-refetch", m) ||
		!b.ack(ctx, "b-ack", m) ||
		!t.record("reopen", 0, t.server.Restart() == nil) ||
		!t.expect("b-clear", b.get(ctx, inbox), 200, empty) {
		return false
	}
	reply := message{from: "b", to: "a", key: "trial-02", body: "Green boat 02"}
	return b.send(ctx, "reply-b-to-a", &reply) &&
		t.expect("a-wake", a.get(ctx, wait), 200, wake) &&
		a.receive(ctx, "a", reply)
}

func (t *trial) withdraw(ctx context.Context, a, b client) bool {
	replacement, err := t.gate.Rotate("b", false)
	if err != nil || !t.expect("rotated-denied", b.get(ctx, inbox), 401, "") {
		return false
	}
	b.Mailbox = replacement
	if !t.expect("replacement", b.get(ctx, inbox), 200, empty) {
		return false
	}
	if !b.interrupt(ctx, "b", "wait-revoked", 401, func() bool {
		return t.expect("overlap", b.get(ctx, wait), 429, "") && t.gate.Revoke("b", true) == nil
	}) || !t.expect("revoked-denied", b.get(ctx, wait), 401, "") ||
		!t.expect("mailbox-retained", b.get(ctx, inbox), 200, empty) {
		return false
	}

	m := message{from: "a", to: "b", key: "trial-05", body: "Blue kite 05"}
	if !a.send(ctx, "outstanding-send", &m) || !b.pending(ctx, "outstanding-check", m) ||
		!a.interrupt(ctx, "a", "wait-withdrawn", 403, func() bool {
			return t.gate.Withdraw("a") == nil
		}) {
		return false
	}
	next := message{to: "b", key: "trial-06", body: "Blue kite 06"}
	return t.expect("withdrawn-read", b.get(ctx, m.path()), 403, "") &&
		t.expect("withdrawn-inbox", b.get(ctx, inbox), 403, "") &&
		t.expect("withdrawn-send", a.request(ctx, http.MethodPost, messages, next.payload()), 403, "")
}

// Act only once the gate has admitted the poll. Join the request on every exit.
func (c client) interrupt(ctx context.Context, owner, label string, status int, act func() bool) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan response, 1)
	go func() { done <- c.get(ctx, wait) }()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for !c.gate.Waiting(owner) {
		select {
		case <-tick.C:
		case <-done:
			return false
		case <-ctx.Done():
			<-done
			return false
		}
	}
	if !act() {
		cancel()
		<-done
		return false
	}
	return c.expect(label, <-done, status, "")
}
