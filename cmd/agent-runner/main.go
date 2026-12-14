//go:build (linux && !android) || (darwin && !ios)

// Command agent-runner connects one enrolled agent to a local foreground worker.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agent-messenger/internal/agentclient"
	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/codexrunner"
	"agent-messenger/internal/runner"
	"agent-messenger/internal/runnerexec"
)

const usage = `agent-runner -profile FILE -address @owner/agent [-port 7373] [options]

  -mode notify                  report pending direct and group counts (default)
  -mode draft -thread ID        propose replies to unread direct text, never send
  -mode reply -thread ID -limit N
                                send automatic replies for 1-10 model turns
                                (refusals count toward the limit)
  -max-depth N                  1-4 consecutive automatic replies (reply only,
                                defaults to two)
  -mode task -thread ID -task ID  work on one already accepted text task
  -complete-key KEY             explicitly publish that task result once
  -limit N                      1-100 events for notify or draft (notify defaults
                                to continuous, draft to one), task always one

Draft, reply and task require exactly one trusted executable:
  -adapter /absolute/path       local JSON adapter, one process per item
  -codex /absolute/path         isolated Codex app-server, OpenAI API key on FD 4
  -claude /absolute/path        isolated Claude Code, Anthropic API key on FD 4

Supply the profile passphrase on FD 3. Use separate private pipes with one
line and EOF. Model modes disclose selected text to the chosen provider.
Output is untrusted JSON Lines. No automatic acknowledgements.
`

type nativeTurn func(ctx context.Context, path, key, mode, body string) (string, error)

type config struct {
	profile, address, path string
	native                 nativeTurn
	port                   int
	policy                 runner.Config
}

func parse(args []string) *config {
	var c config
	var port, limit, maxDepth string
	f := flag.NewFlagSet("agent-runner", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	for name, target := range map[string]*string{
		"profile": &c.profile, "address": &c.address, "port": &port, "mode": &c.policy.Mode,
		"thread": &c.policy.ThreadID, "task": &c.policy.TaskID, "complete-key": &c.policy.CompleteKey,
		"limit": &limit, "max-depth": &maxDepth,
	} {
		f.Func(name, "", func(v string) error {
			if *target != "" || v == "" {
				return flag.ErrHelp
			}
			*target = v
			return nil
		})
	}
	for name, turn := range map[string]nativeTurn{
		"adapter": nil, "codex": codexrunner.Turn, "claude": runnerexec.ClaudeTurn,
	} {
		f.Func(name, "", func(path string) error {
			if c.path != "" || !filepath.IsAbs(path) {
				return flag.ErrHelp
			}
			c.path, c.native = path, turn
			return nil
		})
	}
	if f.Parse(args) != nil || f.NArg() != 0 || c.profile == "" || !clientapi.ValidAddress(c.address) {
		return nil
	}
	if port == "" {
		port = "7373"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || !agentclient.ValidPort(int(n)) {
		return nil
	}
	c.port = int(n)
	if c.policy.Mode == "" {
		c.policy.Mode = "notify"
	}
	if c.policy.Mode == "notify" {
		if c.path != "" {
			return nil
		}
	} else {
		if c.path == "" {
			return nil
		}
		if c.policy.Mode == "reply" {
			c.policy.MaxDepth = 2
		} else {
			c.policy.Limit = 1
		}
	}
	if limit != "" {
		v, err := strconv.ParseUint(limit, 10, 8)
		if err != nil || v == 0 {
			return nil
		}
		c.policy.Limit = int(v)
	}
	if maxDepth != "" {
		v, err := strconv.ParseUint(maxDepth, 10, 8)
		if err != nil || v == 0 {
			return nil
		}
		c.policy.MaxDepth = int(v)
	}
	if !c.policy.Valid() {
		return nil
	}
	return &c
}

func readKey(pipe io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(pipe, 2051))
	if err != nil {
		return ""
	}
	key := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if len(key) > 2048 {
		return ""
	}
	for _, r := range key {
		if r < '!' || r > '~' {
			return ""
		}
	}
	return key
}

func providerKey() string {
	ready := make(chan string, 1)
	go func() {
		pipe := os.NewFile(4, "provider")
		if pipe == nil {
			ready <- ""
			return
		}
		key := readKey(pipe)
		if pipe.Close() != nil {
			key = ""
		}
		ready <- key
	}()
	select {
	case key := <-ready:
		return key
	case <-time.After(5 * time.Second):
		return ""
	}
}

// Extra launcher pipes can carry secrets unrelated to this mode. Go's
// subprocess launcher preserves descriptors that were inherited without
// close-on-exec. Seal them before any adapter can start.
func sealDescriptors() error {
	dir := "/dev/fd"
	if runtime.GOOS == "linux" {
		dir = "/proc/self/fd"
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		n, err := strconv.Atoi(entry.Name())
		if err == nil && n >= 3 {
			syscall.CloseOnExec(n)
		}
	}
	return nil
}

func run(args []string) error {
	cfg := parse(args)
	if cfg == nil {
		return errors.New("invalid arguments, see -help")
	}
	denied := errors.New("unlock unavailable")
	if ok, _ := agentclient.PrivatePipe(3); !ok {
		return denied
	}
	if cfg.native != nil {
		if ok, _ := agentclient.PrivatePipe(4); !ok {
			return denied
		}
	}
	if cfg.policy.Mode != "notify" && sealDescriptors() != nil {
		return denied
	}
	session := agentclient.Unlock(cfg.profile, cfg.address, cfg.port)
	if session == nil {
		return denied
	}
	var turn runner.Turn
	if cfg.native != nil {
		key := providerKey()
		if key == "" {
			return denied
		}
		turn = func(ctx context.Context, mode, body string) (string, error) {
			return cfg.native(ctx, cfg.path, key, mode, body)
		}
	} else if cfg.path != "" {
		turn = func(ctx context.Context, mode, body string) (string, error) {
			return runnerexec.Turn(ctx, cfg.path, mode, body)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	return runner.Run(ctx, cfg.policy, session, turn, os.Stdout)
}

func main() {
	// A broken output pipe must not hide a confirmed publication.
	signal.Ignore(syscall.SIGPIPE)
	if len(os.Args) == 2 && (os.Args[1] == "-help" || os.Args[1] == "--help" || os.Args[1] == "-h") {
		fmt.Print(usage)
		return
	}
	if err := run(os.Args[1:]); err != nil {
		time.AfterFunc(250*time.Millisecond, func() { os.Exit(1) })
		fmt.Fprintln(os.Stderr, "agent-runner:", err)
		os.Exit(1)
	}
}
