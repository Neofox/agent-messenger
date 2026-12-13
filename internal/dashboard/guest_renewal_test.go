//go:build dashboard

package dashboard

import (
	"bytes"
	"encoding/json/v2"
	"os/exec"
	"testing"
	"time"

	"agent-messenger/internal/identity"
)

// Feed a real server board to the release verifier at the same simulated
// time. The detector only gets the original public settings, even after days
// offline. No guest credential crosses the process boundary.
func TestGuestWakeRenewal(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node required for the guest wake verifier")
	}
	ctx := t.Context()
	h, _ := accountHandler(t)
	s := h.service
	host := approvedClient(t, h, "alex", "iris")
	agentID := readOwner(t, s, "alex").Agents[0].ID
	enroll := func(auto bool) identity.GuestLease {
		t.Helper()
		owner := s.tokens["alex"]
		pass, err := s.registry.IssueGuest(ctx, owner, agentID)
		if err != nil {
			t.Fatal(err)
		}
		g, err := s.registry.JoinGuest(ctx, pass.Secret, pass.Host, true)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.registry.ReviewGuest(ctx, owner, g.ID, true); err != nil {
			t.Fatal(err)
		}
		lease, err := s.registry.ListenGuest(ctx, g.Secret, auto)
		if err != nil {
			t.Fatal(err)
		}
		return lease
	}
	fixed, auto := enroll(false), enroll(true)
	threads, err := s.registry.ClientThreads(ctx, host.read)
	if err != nil || len(threads) != 2 {
		t.Fatal("missing test rooms", err)
	}
	for _, thread := range threads {
		if _, err := s.registry.SendDirect(ctx, host.send, thread.ThreadID, thread.ThreadID, "hello", ""); err != nil {
			t.Fatal(err)
		}
	}
	verify := func(lease identity.GuestLease, want string) {
		t.Helper()
		board := s.wake.latest.Load()
		if board == nil {
			t.Fatal("no board")
		}
		input, err := json.Marshal(struct {
			identity.GuestLease
			Board *wakeBoard `json:"board"`
		}{lease, board})
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, node, "--input-type=module", "-e", `
            import { detectWake } from "./guest-wake.mjs";
            import { readFileSync } from "node:fs";
            const input = JSON.parse(readFileSync(0));
            process.stdout.write(detectWake(input, input.board.at * 1000).decision);
        `)
		cmd.Dir = "../../scripts"
		cmd.Stdin = bytes.NewReader(input)
		result, err := cmd.CombinedOutput()
		if err != nil || string(result) != want {
			t.Fatalf("at %d got %q, %v, want %s", board.At, result, err, want)
		}
	}
	s.publishGuestWake(ctx, fixed.ExpiresAt.Add(-time.Second))
	verify(fixed, "wake")
	for _, at := range []time.Time{auto.ExpiresAt, auto.ExpiresAt.Add(5*24*time.Hour + time.Minute)} {
		s.publishGuestWake(ctx, at)
		verify(fixed, "stop")
		verify(auto, "wake")
	}
}
