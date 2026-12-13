//go:build (linux && !android) || (darwin && !ios)

// Package agentclient implements terminal actions and sessions against a local dashboard.
package agentclient

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
)

type summary struct {
	identity
	Code   string            `json:"comparisonCode"`
	Grants map[string]string `json:"grants,omitempty"`
}

func (p profile) summary() summary { return summary{identity: p.identity, Code: p.ID[4:20]} }

func (c client) status(p profile) (summary, error) {
	out := p.summary()
	out.Grants = make(map[string]string)
	var failed error
	for _, scope := range scopes {
		state := "active"
		if err := c.verify(context.Background(), p.identity, scope, p.Keys[scope]); err != nil {
			failed = err
			state = err.Error()
		}
		out.Grants[scope] = state
	}
	return out, failed
}

func (c command) claim(s *store, pass, invitation string) (any, error) {
	p, err := newProfile(c.args[0], c.port)
	if err != nil || s.save(p, pass) != nil {
		return nil, errProfile
	}
	d := p.digests()
	in := map[string]string{"address": p.Address, "invitation": invitation, "readDigest": d.Read, "sendDigest": d.Send, "listenDigest": d.Listen}
	var got identity
	// Never remove the prepared file. Even a failed exchange may have consumed the invitation.
	if err = c.post(context.Background(), "claim", "", in, &got); err != nil {
		return nil, err
	}
	if got != p.identity {
		return nil, errDenied
	}
	return p.summary(), nil
}

func (c command) execute(in *os.File, prompt io.Writer) (any, error) {
	ctx := context.Background()
	s, err := openStore(c.file)
	if err != nil {
		return nil, errProfile
	}
	defer s.Close()
	if (s.original == nil) != (c.action == "claim") {
		return nil, errProfile
	}
	pass, value, err := readInput(c.action, in, prompt)
	if err != nil {
		return nil, err
	}
	if c.action == "claim" {
		return c.claim(s, pass, value)
	}
	p, err := s.load(pass, c.port)
	if err != nil {
		return nil, err
	}
	switch c.action {
	case "status":
		return c.status(p)
	case "install":
		scope := c.args[0]
		for _, old := range p.Keys {
			if old == value {
				return nil, errInput
			}
		}
		if err = c.verify(ctx, p.identity, scope, value); err != nil {
			return nil, err
		}
		p.Keys[scope] = value
		if s.save(p, pass) != nil {
			return nil, errProfile
		}
		return p.summary(), nil
	}
	c.local = p.Address
	if c.action == "start" && !c.validPeer(c.args[0]) {
		return nil, errInput
	}
	scope := "read"
	if c.action == "send" || c.action == "start" {
		scope = "send"
	}
	key := p.Keys[scope]
	if err = c.verify(ctx, p.identity, scope, key); err != nil {
		return nil, err
	}
	switch c.action {
	case "threads":
		return c.threads(ctx, key)
	case "start":
		return c.start(ctx, key, c.args[0], c.args[1], value)
	case "inbox":
		var after string
		if len(c.args) == 1 {
			after = c.args[0]
		}
		return c.inbox(ctx, key, after)
	case "ack":
		return c.ack(ctx, key, c.args[0], c.args[1])
	case "read":
		return c.read(ctx, key, c.args[0], c.args[1])
	case "send":
		var replyTo string
		if len(c.args) == 3 {
			replyTo = c.args[2]
		}
		return c.send(ctx, key, c.args[0], c.args[1], value, replyTo)
	default:
		return nil, errInput
	}
}

// Run emits a single JSON result. Only controlled errors and validated typed
// responses cross the output boundary, including on partial status failure.
func Run(args []string, in *os.File, out, prompt io.Writer) int {
	cmd, err := parse(args)
	var result any
	if err == nil {
		result, err = cmd.execute(in, prompt)
	}
	code := 0
	if err != nil {
		code = 1
		if result == nil {
			result = map[string]string{"error": err.Error()}
		}
	}
	data, e := json.Marshal(result)
	if e != nil {
		return 1
	}
	var line strings.Builder
	for _, r := range string(data) {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			fmt.Fprintf(&line, "\\u%04x", r)
		} else {
			line.WriteRune(r)
		}
	}
	if _, e = fmt.Fprintln(out, line.String()); e != nil {
		return 1
	}
	return code
}
