//go:build (linux && !android) || (darwin && !ios)

package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"agent-messenger/internal/agentclient"
	"agent-messenger/internal/clientapi"
)

const (
	thread = "AAAAAAAAAAAAAAAAAAAAAA"
	first  = "BAAAAAAAAAAAAAAAAAAAAA"
	second = "CAAAAAAAAAAAAAAAAAAAAA"
)

func TestRunnerPolicy(t *testing.T) {
	for _, cfg := range []Config{
		{Mode: "notify"}, {Mode: "notify", Limit: 100},
		{Mode: "draft", ThreadID: thread, Limit: 1}, {Mode: "draft", ThreadID: thread, Limit: 100},
		{Mode: "reply", ThreadID: thread, Limit: 1, MaxDepth: 1},
		{Mode: "reply", ThreadID: thread, Limit: 10, MaxDepth: 4},
		{Mode: "task", ThreadID: thread, TaskID: first, Limit: 1},
		{Mode: "task", ThreadID: thread, TaskID: first, Limit: 1, CompleteKey: "result-1"},
	} {
		if !cfg.Valid() {
			t.Errorf("rejected valid policy %+v", cfg)
		}
	}
	for _, cfg := range []Config{
		{}, {Mode: "reply", Limit: 1},
		{Mode: "notify", Limit: -1}, {Mode: "notify", Limit: 101},
		{Mode: "notify", ThreadID: thread}, {Mode: "notify", TaskID: first}, {Mode: "notify", CompleteKey: "key"},
		{Mode: "draft", Limit: 1}, {Mode: "draft", ThreadID: "bad", Limit: 1},
		{Mode: "draft", ThreadID: thread}, {Mode: "draft", ThreadID: thread, Limit: 101},
		{Mode: "draft", ThreadID: thread, TaskID: first, Limit: 1},
		{Mode: "draft", ThreadID: thread, Limit: 1, CompleteKey: "key"},
		{Mode: "reply", ThreadID: thread, Limit: 1}, {Mode: "reply", ThreadID: thread, MaxDepth: 2},
		{Mode: "reply", ThreadID: thread, Limit: 1, MaxDepth: -1},
		{Mode: "reply", ThreadID: thread, Limit: 1, MaxDepth: 5},
		{Mode: "reply", ThreadID: thread, Limit: 11, MaxDepth: 1},
		{Mode: "reply", ThreadID: thread, Limit: 1, MaxDepth: 2, CompleteKey: "key"},
		{Mode: "reply", ThreadID: thread, Limit: 1, MaxDepth: 2, TaskID: first},
		{Mode: "notify", MaxDepth: 1}, {Mode: "draft", ThreadID: thread, Limit: 1, MaxDepth: 1},
		{Mode: "task", ThreadID: thread, TaskID: first, Limit: 1, MaxDepth: 1},
		{Mode: "task", TaskID: first, Limit: 1}, {Mode: "task", ThreadID: thread, Limit: 1},
		{Mode: "task", ThreadID: thread, TaskID: "bad", Limit: 1},
		{Mode: "task", ThreadID: thread, TaskID: first}, {Mode: "task", ThreadID: thread, TaskID: first, Limit: 2},
		{Mode: "task", ThreadID: thread, TaskID: first, Limit: 1, CompleteKey: "bad key"},
	} {
		if cfg.Valid() {
			t.Errorf("accepted invalid policy %+v", cfg)
		}
	}
}

const (
	idle     = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	active   = "BAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	replaced = "CAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
)

var failure = errors.New("private diagnostics")

// Any operation outside the configured policy is a test failure.
type session struct {
	wait     func(string) (agentclient.Signal, error)
	counts   func() (agentclient.Counts, error)
	read     func(clientapi.RunnerRequest) (clientapi.RunnerItem, error)
	send     func() error
	reply    func(string, string, string, int) (string, error)
	complete func(string, string, string, string) (string, error)
}

func (s session) Wait(_ context.Context, cursor string) (agentclient.Signal, error) {
	return s.wait(cursor)
}
func (s session) Counts(context.Context) (agentclient.Counts, error) {
	if s.counts == nil {
		return agentclient.Counts{}, failure
	}
	return s.counts()
}
func (s session) RunnerItem(_ context.Context, req clientapi.RunnerRequest) (clientapi.RunnerItem, error) {
	return s.read(req)
}
func (s session) CheckSend(context.Context) error { return s.send() }
func (s session) Reply(_ context.Context, threadID, sourceID, text string, maxDepth int) (string, error) {
	return s.reply(threadID, sourceID, text, maxDepth)
}
func (s session) Complete(_ context.Context, threadID, taskID, key, text string) (string, error) {
	return s.complete(threadID, taskID, key, text)
}

// The first message lands between the baseline signal and the first count.
// One limit slot must still be available for the following delivery.
func TestNotifyDoesNotChargeTwiceForDeliveryDuringCounts(t *testing.T) {
	for _, replacement := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			current := idle
			s := session{
				wait: func(cursor string) (agentclient.Signal, error) {
					if cursor == active {
						current = replaced
					}
					if cursor == replaced {
						t.Fatal("missed second delivery")
					}
					return agentclient.Signal{Cursor: current, Pending: current != idle}, nil
				},
				counts: func() (agentclient.Counts, error) {
					if current == idle {
						current = active
					}
					if current == replaced && !replacement {
						return agentclient.Counts{Direct: 2}, nil
					}
					return agentclient.Counts{Direct: 1}, nil
				},
			}
			var out bytes.Buffer
			err := Run(t.Context(), Config{Mode: "notify", Limit: 2}, s, nil, &out)
			one := `{"direct":1,"group":0}` + "\n"
			second := `{"direct":2,"group":0}` + "\n"
			if replacement {
				second = one
			}
			if err != nil || current != replaced || out.String() != one+second {
				t.Fatalf("duplicate first delivery consumed second notification, replacement %t, output %q, err %v", replacement, out.String(), err)
			}
		})
	}
}

func TestNotifyDoesNotSpinOrPublishUnstableCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		calls := 0
		s := session{
			wait: func(string) (agentclient.Signal, error) {
				calls++
				if calls > 6 {
					t.Fatal("busy loop during sustained changes")
				}
				cursor := active
				if calls%2 == 0 {
					cursor = replaced
				}
				return agentclient.Signal{Cursor: cursor, Pending: true}, nil
			},
			counts: func() (agentclient.Counts, error) { return agentclient.Counts{Direct: 1}, nil },
		}
		var out bytes.Buffer
		if err := Run(ctx, Config{Mode: "notify", Limit: 1}, s, nil, &out); !errors.Is(err, context.DeadlineExceeded) || out.Len() != 0 {
			t.Fatalf("issued unstable notification %q, err %v", out.String(), err)
		}
	})
}

func TestNotifyReconcilesEqualTotalsAndSilentTimeouts(t *testing.T) {
	for _, initial := range []bool{true, false} {
		steps := []struct {
			cursor        string
			direct, group int
		}{
			{active, 1, 2}, {active, 1, 2}, {replaced, 1, 2},
			{replaced, 0, 2}, {idle, 0, 0}, {idle, 0, 0}, {active, 0, 2},
		}
		i := 0
		if !initial {
			i = -1
		}
		prev := ""
		s := session{
			wait: func(cursor string) (agentclient.Signal, error) {
				if cursor == "" && prev != "" {
					return agentclient.Signal{Cursor: prev, Pending: prev != idle}, nil
				}
				if cursor != prev {
					t.Fatalf("expected previous cursor, got %q", cursor)
				}
				prev = idle
				if i >= 0 {
					prev = steps[i].cursor
				}
				return agentclient.Signal{Cursor: prev, Pending: prev != idle}, nil
			},
			counts: func() (agentclient.Counts, error) {
				i++
				if i == 0 {
					return agentclient.Counts{}, nil
				}
				row := steps[i-1]
				return agentclient.Counts{Direct: row.direct, Group: row.group}, nil
			},
		}
		var out bytes.Buffer
		err := Run(t.Context(), Config{Mode: "notify", Limit: 4}, s, func(context.Context, string, string) (string, error) {
			t.Error("unexpected model call")
			return "", failure
		}, &out)
		want := `{"direct":1,"group":2}
{"direct":1,"group":2}
{"direct":0,"group":2}
{"direct":0,"group":2}
`
		if err != nil || out.String() != want || i != len(steps) {
			t.Fatalf("initial %t, notifications %q, err %v", initial, out.String(), err)
		}
	}
}

func TestNotifyRetriesOnlyTransientOutageWithBoundedBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var last time.Time
		calls := 0
		s := session{
			wait: func(string) (agentclient.Signal, error) {
				calls++
				if !last.IsZero() {
					if d := time.Since(last); d < time.Second || d > 30*time.Second {
						t.Fatalf("unbounded retry delay %v", d)
					}
				}
				last = time.Now()
				if calls < 9 {
					return agentclient.Signal{}, agentclient.ErrTransient
				}
				if calls > 9 {
					t.Fatal("retried non-transient error")
				}
				return agentclient.Signal{Cursor: idle}, nil
			},
			counts: func() (agentclient.Counts, error) { return agentclient.Counts{}, failure },
		}
		if err := Run(t.Context(), Config{Mode: "notify"}, s, nil, io.Discard); err == nil || strings.Contains(err.Error(), "private") || calls != 9 {
			t.Fatalf("wrong retry behavior after %d calls, err %v", calls, err)
		}
	})
}

func TestNotifyCancellationStopsBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		start := time.Now()
		s := session{wait: func(string) (agentclient.Signal, error) { return agentclient.Signal{}, agentclient.ErrTransient }}
		if err := Run(ctx, Config{Mode: "notify"}, s, nil, io.Discard); err == nil || time.Since(start) != time.Millisecond {
			t.Fatal("did not stop on cancellation")
		}
	})
}

func TestDraftDrainsBacklogAndKeepsPositionAcrossReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := clientapi.RunnerItem{ThreadID: thread, ID: first, Body: "private A"}
		b := clientapi.RunnerItem{ThreadID: thread, ID: second, Body: "private B"}
		c := clientapi.RunnerItem{ThreadID: thread, ID: "DAAAAAAAAAAAAAAAAAAAAA", Body: "private C"}
		reads := []struct {
			after, id string
			item      clientapi.RunnerItem
		}{
			{"", "", a}, {"", first, a},
			{first, "", b}, {"", second, b},
			{second, "", clientapi.RunnerItem{}},
			{second, "", c}, {"", c.ID, c},
		}
		waited := 0
		s := session{
			wait: func(cursor string) (agentclient.Signal, error) {
				if cursor != "" {
					if cursor != active || len(reads) != 2 {
						t.Fatal("blocked while backlog was available")
					}
					waited++
					if waited == 1 {
						return agentclient.Signal{}, agentclient.ErrTransient
					}
					return agentclient.Signal{Cursor: replaced, Pending: true}, nil
				}
				return agentclient.Signal{Cursor: active, Pending: true}, nil
			},
			read: func(req clientapi.RunnerRequest) (clientapi.RunnerItem, error) {
				step := reads[0]
				reads = reads[1:]
				if req.ThreadID != thread || req.Mode != "draft" || req.After != step.after || req.ID != step.id {
					t.Fatalf("unexpected selection %v", req)
				}
				return step.item, nil
			},
		}
		var out bytes.Buffer
		var bodies []string
		err := Run(t.Context(), Config{Mode: "draft", ThreadID: thread, Limit: 3}, s, func(_ context.Context, mode, body string) (string, error) {
			if mode != "draft" {
				t.Error("wrong turn mode")
			}
			bodies = append(bodies, body)
			return "line\n\u202e\x1b!", nil
		}, &out)
		if err != nil || strings.Join(bodies, ",") != "private A,private B,private C" || len(reads) != 0 || waited != 2 {
			t.Fatalf("turns: %v; err %v", bodies, err)
		}
		var want string
		for _, id := range []string{first, second, c.ID} {
			want += `{"mode":"draft","threadId":"` + thread + `","id":"` + id + `","text":"line\n\u202e\u001b!"}` + "\n"
		}
		if out.String() != want {
			t.Fatalf("unsafe or unexpected draft output %q", out.String())
		}
	})
}

func available(string) (agentclient.Signal, error) { return agentclient.Signal{Cursor: idle}, nil }

func TestDraftDropsStaleResult(t *testing.T) {
	checkDropsStaleResult(t, Config{Mode: "draft", ThreadID: thread, Limit: 1})
}

func TestReplyDropsStaleResult(t *testing.T) {
	checkDropsStaleResult(t, replyConfig())
}

func checkDropsStaleResult(t *testing.T, cfg Config) {
	for _, fault := range []string{"listen", "read", "outage", "body", "id", "empty", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			turned := false
			listens := 0
			s := session{
				wait: func(cursor string) (agentclient.Signal, error) {
					listens++
					if listens > 2 || cursor != "" {
						t.Fatal("expected one fresh listen check")
					}
					if turned && fault == "listen" {
						return agentclient.Signal{}, failure
					}
					return available(cursor)
				},
				read: func(req clientapi.RunnerRequest) (clientapi.RunnerItem, error) {
					item := clientapi.RunnerItem{ThreadID: thread, ID: first, Body: "private"}
					if turned {
						if req.ID != first || listens != 2 {
							t.Fatal("missing fresh listen or exact check")
						}
						switch fault {
						case "read":
							return clientapi.RunnerItem{}, failure
						case "outage":
							return clientapi.RunnerItem{}, agentclient.ErrTransient
						case "body":
							item.Body = "replacement"
						case "id":
							item.ID = second
						case "empty":
							item = clientapi.RunnerItem{}
						case "cancel":
							cancel()
						}
					}
					return item, nil
				},
			}
			if cfg.Mode == "reply" {
				s.send = func() error { return nil }
				s.reply = func(string, string, string, int) (string, error) {
					t.Fatal("published stale answer")
					return "", failure
				}
			}
			var out bytes.Buffer
			err := Run(ctx, cfg, s, func(context.Context, string, string) (string, error) { turned = true; return "private answer", nil }, &out)
			if err == nil || strings.Contains(err.Error(), "private") || !turned || out.Len() != 0 {
				t.Fatalf("unexpected result %q, err %v", out.String(), err)
			}
		})
	}
}

func taskConfig(key string) Config {
	return Config{Mode: "task", ThreadID: thread, TaskID: first, Limit: 1, CompleteKey: key}
}

func taskSession(t *testing.T, deadline time.Time) session {
	return session{
		// An acknowledged task can still be eligible.
		wait: available,
		read: func(req clientapi.RunnerRequest) (clientapi.RunnerItem, error) {
			if req != (clientapi.RunnerRequest{ThreadID: thread, Mode: "task", ID: first}) {
				t.Fatalf("wrong task selector: %+v", req)
			}
			return clientapi.RunnerItem{ThreadID: thread, ID: first, Body: "private input", Deadline: deadline.UTC().Format(time.RFC3339)}, nil
		},
	}
}

func TestTaskPublicationRequiresExplicitKeyAndSuccessfulTurn(t *testing.T) {
	const prefix = `{"mode":"task","threadId":"` + thread + `","id":"` + first + `",`
	for _, tc := range []struct {
		name, key, text, suffix string
		turnErr                 error
		publish                 bool
	}{
		{"local", "", "done", `"text":"done"}`, nil, false},
		{"published", "key", "done", `"text":"done","receiptId":"` + second + `"}`, nil, true},
		{"refused", "key", "", `"refused":true}`, nil, false},
		{"failed", "key", "private output", "", failure, false},
		{"blank", "key", "   ", "", nil, false},
		{"long", "key", strings.Repeat("x", 513), "", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := taskSession(t, time.Now().Add(time.Hour))
			checked, published, turned := false, false, false
			if tc.key != "" {
				s.send = func() error { checked = true; return nil }
			}
			s.complete = func(th, id, key, text string) (string, error) {
				if published || th != thread || id != first || key != "key" || text != "done" {
					t.Fatal("unexpected publication")
				}
				published = true
				return second, nil
			}
			var out bytes.Buffer
			err := Run(t.Context(), taskConfig(tc.key), s, func(_ context.Context, mode, body string) (string, error) {
				if checked != (tc.key != "") || mode != "task" || body != "private input" || turned {
					t.Error("unexpected disclosure or missing send grant check")
				}
				turned = true
				return tc.text, tc.turnErr
			}, &out)
			want := ""
			if tc.suffix != "" {
				want = prefix + tc.suffix + "\n"
			}
			if !turned || published != tc.publish || out.String() != want || (err == nil) != (want != "") || err != nil && strings.Contains(err.Error(), "private") {
				t.Fatalf("unexpected result %q, err %v", out.String(), err)
			}
		})
	}
}

func TestTaskDenialBeforeDisclosure(t *testing.T) {
	for _, fault := range []string{"listen", "read", "send", "expired", "other", "offline"} {
		t.Run(fault, func(t *testing.T) {
			s := taskSession(t, time.Now().Add(time.Hour))
			s.send = func() error { return nil }
			switch fault {
			case "listen":
				s.wait = func(string) (agentclient.Signal, error) { return agentclient.Signal{}, failure }
			case "read":
				s.read = func(clientapi.RunnerRequest) (clientapi.RunnerItem, error) { return clientapi.RunnerItem{}, failure }
			case "send":
				s.send = func() error { return failure }
			case "expired":
				s.read = taskSession(t, time.Now().Add(-time.Hour)).read
			case "other":
				read := s.read
				s.read = func(req clientapi.RunnerRequest) (clientapi.RunnerItem, error) {
					v, err := read(req)
					v.ID = second
					return v, err
				}
			case "offline":
				calls := 0
				s.wait = func(string) (agentclient.Signal, error) {
					calls++
					if calls > 1 {
						t.Fatal("retried pinned task")
					}
					return agentclient.Signal{}, agentclient.ErrTransient
				}
			}
			var out bytes.Buffer
			err := Run(t.Context(), taskConfig("key"), s, func(context.Context, string, string) (string, error) { t.Error("model called"); return "", failure }, &out)
			if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "private") {
				t.Fatal("task denial was not handled safely")
			}
		})
	}
}

func TestTaskDoesNotRetryUncertainPublication(t *testing.T) {
	s := taskSession(t, time.Now().Add(time.Hour))
	s.send = func() error { return nil }
	calls := 0
	s.complete = func(string, string, string, string) (string, error) {
		calls++
		if calls > 1 {
			t.Fatal("retried completion")
		}
		return "", agentclient.ErrTransient
	}
	var out bytes.Buffer
	err := Run(t.Context(), taskConfig("key"), s, func(context.Context, string, string) (string, error) { return "done", nil }, &out)
	if err == nil || err.Error() != "completion status unknown" || out.Len() != 0 || calls != 1 {
		t.Fatalf("incorrect publication status %v", err)
	}
}

func TestCancelSlowTurnAndJoinOnLostAuthority(t *testing.T) {
	for _, fault := range []string{"listen", "read", "send", "stale", "offline", "deadline", "parent"} {
		t.Run(fault, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				changed := func() bool { return time.Since(start) >= time.Second }
				deadline := start.Add(time.Hour)
				if fault == "deadline" {
					deadline = start.Add(time.Second)
				}
				parent := t.Context()
				if fault == "parent" {
					ctx, cancel := context.WithTimeout(parent, time.Second)
					defer cancel()
					parent = ctx
				}
				s := taskSession(t, deadline)
				s.wait = func(cursor string) (agentclient.Signal, error) {
					if changed() && fault == "listen" {
						return agentclient.Signal{}, failure
					}
					if changed() && fault == "offline" {
						return agentclient.Signal{}, agentclient.ErrTransient
					}
					return available(cursor)
				}
				s.send = func() error {
					if changed() && fault == "send" {
						return failure
					}
					return nil
				}
				read := s.read
				s.read = func(req clientapi.RunnerRequest) (clientapi.RunnerItem, error) {
					if changed() && fault == "read" {
						return clientapi.RunnerItem{}, failure
					}
					item, err := read(req)
					if changed() && fault == "stale" {
						item.Deadline = start.Add(2 * time.Hour).UTC().Format(time.RFC3339)
					}
					return item, err
				}
				var out bytes.Buffer
				clean := false
				err := Run(parent, taskConfig("key"), s, func(ctx context.Context, mode, body string) (string, error) {
					select {
					case <-ctx.Done():
						time.Sleep(time.Millisecond)
						clean = true
						return "private", nil
					case <-time.After(5 * time.Second):
						t.Error("kept model running after revocation")
						return "", failure
					}
				}, &out)
				if !clean || err == nil || out.Len() != 0 || time.Since(start) < time.Second || time.Since(start) > 4*time.Second {
					t.Fatalf("did not discard and join canceled turn after %v, err %v", time.Since(start), err)
				}
			})
		})
	}
}

func TestSlowTurnChecksDoNotOpenMoreMail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reads, turns := 0, 0
		s := session{
			wait: available,
			read: func(req clientapi.RunnerRequest) (clientapi.RunnerItem, error) {
				reads++
				if reads > 1 && req.ID != first || reads > 6 {
					t.Fatal("unexpected rescan or excessive polling")
				}
				return clientapi.RunnerItem{ThreadID: thread, ID: first, Body: "note"}, nil
			},
		}
		err := Run(t.Context(), Config{Mode: "draft", ThreadID: thread, Limit: 1}, s, func(context.Context, string, string) (string, error) {
			turns++
			time.Sleep(7 * time.Second)
			return "done", nil
		}, io.Discard)
		if err != nil || turns != 1 || reads < 4 {
			t.Fatalf("reads %d, turns %d, err %v", reads, turns, err)
		}
	})
}

func TestDraftStartupWaitsWithoutCallingModel(t *testing.T) {
	waits := 0
	s := session{
		wait: func(cursor string) (agentclient.Signal, error) {
			waits++
			if waits == 2 && cursor != idle {
				t.Fatal("did not wait on empty queue")
			}
			if waits > 3 {
				t.Fatal("kept waiting after eligible work arrived")
			}
			return available(cursor)
		},
		read: func(req clientapi.RunnerRequest) (clientapi.RunnerItem, error) {
			if waits == 1 {
				return clientapi.RunnerItem{}, nil
			}
			return clientapi.RunnerItem{ThreadID: thread, ID: first, Body: "note"}, nil
		},
	}
	var out bytes.Buffer
	err := Run(t.Context(), Config{Mode: "draft", ThreadID: thread, Limit: 1}, s, func(_ context.Context, _, body string) (string, error) {
		if body != "note" {
			t.Error("empty model turn")
		}
		return "done", nil
	}, &out)
	if err != nil || waits != 3 || !strings.Contains(out.String(), `"text":"done"`) {
		t.Fatalf("empty draft startup, waits %d, err %v", waits, err)
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestOutputFailureStopsRunner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, stall := range []bool{true, false} {
			var out io.Writer = shortWriter{}
			if stall {
				r, w := io.Pipe()
				defer r.Close()
				defer w.Close()
				// A fallback unblock makes an unbounded write fail deterministically.
				stop := time.AfterFunc(10*time.Second, func() { r.Close() })
				defer stop.Stop()
				out = w
			}
			start := time.Now()
			reads := 0
			s := session{
				wait: func(string) (agentclient.Signal, error) {
					return agentclient.Signal{Cursor: active, Pending: true}, nil
				},
				counts: func() (agentclient.Counts, error) {
					reads++
					if reads > 1 {
						t.Fatal("continued after output failure")
					}
					return agentclient.Counts{Direct: 1}, nil
				},
			}
			err := Run(t.Context(), Config{Mode: "notify"}, s, nil, out)
			if err == nil || time.Since(start) > 5*time.Second || reads != 1 {
				t.Fatalf("unbounded output failure after %v, err %v", time.Since(start), err)
			}
		}
	})
}

func TestOutputFailureAfterConfirmedTaskPublication(t *testing.T) {
	s := taskSession(t, time.Now().Add(time.Hour))
	s.send = func() error { return nil }
	s.complete = func(string, string, string, string) (string, error) { return second, nil }
	err := Run(t.Context(), taskConfig("key"), s, func(context.Context, string, string) (string, error) { return "done", nil }, shortWriter{})
	if err == nil || err.Error() != "task completed but output failed" {
		t.Fatalf("lost confirmed publication after output failure, err %v", err)
	}
}

func TestNotifyRejectsMalformedSnapshot(t *testing.T) {
	for _, bad := range []agentclient.Counts{{Direct: -1}, {Group: -1}} {
		s := session{wait: available, counts: func() (agentclient.Counts, error) { return bad, nil }}
		var out bytes.Buffer
		if err := Run(t.Context(), Config{Mode: "notify", Limit: 1}, s, nil, &out); err == nil || out.Len() != 0 {
			t.Fatal("printed malformed counts")
		}
	}
}
