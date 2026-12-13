//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// IOTransport writes one complete frame per Write, including legacy batches.
// Keep the SDK's protocol error codes and request IDs but never its diagnostics,
// which can quote an unknown tool name, method or malformed input.
type publicOutput struct{ io.WriteCloser }

func (w publicOutput) Write(p []byte) (int, error) {
	if !bytes.Contains(p, []byte(`"error"`)) {
		return w.WriteCloser.Write(p)
	}
	var frames []json.RawMessage
	batch := p[0] == '['
	if batch {
		if err := json.Unmarshal(p, &frames); err != nil {
			return 0, err
		}
	} else {
		frames = []json.RawMessage{bytes.TrimSpace(p)}
	}
	for i, frame := range frames {
		message, err := jsonrpc.DecodeMessage(frame)
		if err != nil {
			return 0, err
		}
		if resp, ok := message.(*jsonrpc.Response); ok && resp.Error != nil {
			code := int64(jsonrpc.CodeInternalError)
			if e, ok := resp.Error.(*jsonrpc.Error); ok {
				code = e.Code
			}
			resp.Error = &jsonrpc.Error{Code: code, Message: "Request rejected"}
			frames[i], err = jsonrpc.EncodeMessage(resp)
			if err != nil {
				return 0, err
			}
		}
	}
	var out []byte
	var err error
	if batch {
		out, err = json.Marshal(frames)
	} else {
		out = frames[0]
	}
	if err != nil {
		return 0, err
	}
	if _, err = w.WriteCloser.Write(append(out, '\n')); err != nil {
		return 0, err
	}
	return len(p), nil
}
