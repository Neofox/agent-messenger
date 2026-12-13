//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"bufio"
	"encoding/json/jsontext"
	"io"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

const frameLimit = 64 << 10

// Check the enclosing frame as well as the raw arguments. The SDK otherwise
// accepts two "name" or "arguments" fields, dispatching only the last one.
type strictInput struct {
	io.Closer
	lines   *bufio.Scanner
	pending []byte
	ended   chan error
}

func input(r io.ReadCloser) *strictInput {
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, frameLimit)
	return &strictInput{Closer: r, lines: lines, ended: make(chan error, 1)}
}

func (r *strictInput) Read(p []byte) (int, error) {
	n, err := r.read(p)
	if err != nil {
		select {
		case r.ended <- err:
		default:
		}
	}
	return n, err
}

func (r *strictInput) read(p []byte) (int, error) {
	if len(r.pending) == 0 {
		if !r.lines.Scan() {
			if err := r.lines.Err(); err != nil {
				return 0, err
			}
			return 0, io.EOF
		}
		frame := r.lines.Bytes()
		if !jsontext.Value(frame).IsValid() {
			// A recognizable malformed tool call should get a protocol error
			// without dispatch. Let the SDK reject the missing parameters.
			msg, err := jsonrpc.DecodeMessage(frame)
			req, ok := msg.(*jsonrpc.Request)
			if err != nil || !ok || !req.IsCall() || req.Method != "tools/call" {
				return 0, io.ErrUnexpectedEOF
			}
			req.Params = nil
			frame, err = jsonrpc.EncodeMessage(req)
			if err != nil {
				return 0, err
			}
		}
		r.pending = append(frame, '\n')
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}
