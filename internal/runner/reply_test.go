//go:build (linux && !android) || (darwin && !ios)

package runner

import (
	"bytes"
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"agent-messenger/internal/agentclient"
	"agent-messenger/internal/clientapi"
)

func replyConfig() Config {
	return Config{Mode: "reply", ThreadID: thread, Limit: 2, MaxDepth: 3}
}

func TestReplyCancellationDuringIdleWait(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := session{wait: func(string) (agentclient.Signal, error) {
		cancel()
		return agentclient.Signal{}, ctx.Err()
	}}
	err := Run(ctx, replyConfig(), s, func(context.Context, string, string) (string, error) {
		t.Error("called model while idle")
		return "", failure
	}, io.Discard)
	if err != context.Canceled {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestReplyIgnoresIdleSignalsAndDrainsBacklogAfterRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const receipt = "DAAAAAAAAAAAAAAAAAAAAA"
		a := clientapi.RunnerItem{ThreadID: thread, ID: first, Body: "FYI"}
		b := clientapi.RunnerItem{ThreadID: thread, ID: second, Body: "Ready?"}
		reads := []struct {
			after, id string
			item      clientapi.RunnerItem
		}{
			{"", "", clientapi.RunnerItem{}},
			{"", "", a}, {"", first, a},
			{first, "", b}, {"", second, b},
		}
		waits, checks, turns, sends := 0, 0, 0, 0
		s := session{
			wait: func(cursor string) (agentclient.Signal, error) {
				waits++
				want := ""
				if waits == 2 || waits == 3 {
					want = active
				}
				if cursor != want || waits > 6 {
					t.Fatalf("wait %d with cursor %q", waits, cursor)
				}
				if waits == 2 {
					return agentclient.Signal{}, agentclient.ErrTransient
				}
				return agentclient.Signal{Cursor: active, Pending: true}, nil
			},
			read: func(req clientapi.RunnerRequest) (clientapi.RunnerItem, error) {
				if len(reads) == 0 {
					t.Fatal("read past turn budget")
				}
				step := reads[0]
				reads = reads[1:]
				if req != (clientapi.RunnerRequest{ThreadID: thread, Mode: "reply", After: step.after, ID: step.id, MaxDepth: 3}) {
					t.Fatalf("unexpected selection %+v", req)
				}
				return step.item, nil
			},
			send: func() error { checks++; return nil },
			reply: func(th, id, text string, depth int) (string, error) {
				sends++
				if len(reads) != 0 || checks != 4 || th != thread || id != second || text != "yes" || depth != 3 {
					t.Fatal("published a refusal or an unverified answer")
				}
				return receipt, nil
			},
		}
		var out bytes.Buffer
		err := Run(t.Context(), replyConfig(), s, func(_ context.Context, mode, body string) (string, error) {
			turns++
			if mode != "reply" || checks != 2*turns-1 {
				t.Error("missing reply mode or send check before model")
			}
			switch body {
			case "FYI":
				return "", nil
			case "Ready?":
				return "yes", nil
			}
			t.Error("unexpected model input")
			return "", failure
		}, &out)
		want := `{"mode":"reply","threadId":"` + thread + `","id":"` + first + `","refused":true}
{"mode":"reply","threadId":"` + thread + `","id":"` + second + `","text":"yes","receiptId":"` + receipt + `"}
`
		if err != nil || turns != 2 || sends != 1 || out.String() != want {
			t.Fatalf("turns %d, sends %d, output %q, err %v", turns, sends, out.String(), err)
		}
	})
}

func replySession() session {
	return session{
		wait: available,
		read: func(clientapi.RunnerRequest) (clientapi.RunnerItem, error) {
			return clientapi.RunnerItem{ThreadID: thread, ID: first, Body: "private input"}, nil
		},
		send: func() error { return nil },
	}
}

func TestReplySendGrantIsRequiredBeforeDuringAndAfterTurn(t *testing.T) {
	for _, stage := range []string{"before", "during", "after"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := replySession()
				checks := 0
				s.send = func() error {
					checks++
					if stage == "before" || checks > 1 {
						return failure
					}
					return nil
				}
				turned := false
				var out bytes.Buffer
				err := Run(t.Context(), replyConfig(), s, func(ctx context.Context, _, _ string) (string, error) {
					turned = true
					if stage == "during" {
						select {
						case <-ctx.Done():
						case <-time.After(5 * time.Second):
							t.Error("continued after send grant revoked")
						}
					}
					return "private answer", nil
				}, &out)
				if err != errAccess || turned != (stage != "before") || out.Len() != 0 {
					t.Fatalf("turned %t, output %q, err %v", turned, out.String(), err)
				}
			})
		})
	}
}

func TestReplyDoesNotRetryPublication(t *testing.T) {
	for _, tc := range []struct {
		name, receipt string
		err           error
		want          string
	}{
		{"offline", "", agentclient.ErrTransient, "reply status unknown"},
		{"denied", "", failure, "reply status unknown"},
		{"invalid receipt", "bad", nil, "reply status unknown"},
		{"source as receipt", first, nil, "reply status unknown"},
		{"broken output", second, nil, "reply sent but output failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := replySession()
			calls := 0
			s.reply = func(string, string, string, int) (string, error) {
				calls++
				if calls > 1 {
					t.Fatal("retried reply")
				}
				return tc.receipt, tc.err
			}
			var buf bytes.Buffer
			var out io.Writer = &buf
			if tc.name == "broken output" {
				out = shortWriter{}
			}
			err := Run(t.Context(), replyConfig(), s, func(context.Context, string, string) (string, error) {
				return "answer", nil
			}, out)
			if calls != 1 || err == nil || err.Error() != tc.want || buf.Len() != 0 {
				t.Fatalf("calls %d, output %q, err %v", calls, buf.String(), err)
			}
		})
	}
}
