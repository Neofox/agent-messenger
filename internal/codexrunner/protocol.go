//go:build (linux && !android) || (darwin && !ios)

package codexrunner

import (
	"bufio"
	"encoding/json/v2"
	"io"

	"agent-messenger/internal/runnerexec"
)

// The connection is dedicated to one turn, with at most one outstanding
// request. A server request (method plus id) is never a response or telemetry.
type server struct {
	in     io.Writer
	out    *bufio.Scanner
	id     int
	thread string
}

func (s *server) send(msg object) bool {
	data, err := json.Marshal(msg)
	if err != nil {
		return false
	}
	_, err = s.in.Write(append(data, '\n'))
	return err == nil
}

func (s *server) call(method string, params object) object {
	s.id++
	if !s.send(object{"method": method, "id": s.id, "params": params}) {
		return nil
	}
	msg := s.next()
	if msg["id"] != float64(s.id) {
		return nil
	}
	return asObject(msg["result"])
}

// Filter only expected housekeeping events. An unknown event, server request,
// RPC error, or a message for another thread aborts the entire invocation.
func (s *server) next() object {
	for s.out.Scan() {
		var msg object
		if json.Unmarshal(s.out.Bytes(), &msg) != nil {
			return nil
		}
		_, hasID := msg["id"]
		_, hasMethod := msg["method"]
		_, hasResult := msg["result"]
		_, hasError := msg["error"]
		if hasID == hasMethod || hasError || hasResult != hasID {
			return nil
		}
		if hasID {
			return msg
		}
		p := asObject(msg["params"])
		if p == nil {
			return nil
		}
		if thread, exists := p["threadId"]; exists && (s.thread == "" || thread != s.thread) {
			return nil
		}
		switch msg["method"] {
		case "remoteControl/status/changed":
			if p["status"] != "disabled" {
				return nil
			}
		case "account/login/completed":
			if p["success"] != true {
				return nil
			}
		case "account/updated":
			if p["authMode"] != "apikey" {
				return nil
			}
		case "account/rateLimits/updated", "thread/status/changed", "thread/readState/changed":
		case "thread/started":
			if s.thread == "" || asObject(p["thread"])["id"] != s.thread {
				return nil
			}
		default:
			return msg
		}
	}
	return nil
}

func (s *server) finish(turn object) (string, error) {
	id, _ := turn["id"].(string)
	if id == "" || turn["status"] != "inProgress" || turn["error"] != nil || !emptyList(turn["items"]) {
		return "", errTurn
	}
	started := s.next()
	params := asObject(started["params"])
	t := asObject(params["turn"])
	if started["method"] != "turn/started" || params["threadId"] != s.thread || t["id"] != id ||
		t["status"] != "inProgress" || t["error"] != nil || !emptyList(t["items"]) {
		return "", errTurn
	}

	active := map[string]string{}
	seen := map[string]bool{}
	var finalID, text string
	for {
		msg := s.next()
		p := asObject(msg["params"])
		if p["threadId"] != s.thread {
			return "", errTurn
		}
		if msg["method"] == "turn/completed" {
			t := asObject(p["turn"])
			if len(active) != 0 || finalID == "" || t["id"] != id || t["status"] != "completed" || t["error"] != nil || !matchesSummary(t, finalID, text) {
				return "", errTurn
			}
			return runnerexec.ParseResult([]byte(text))
		}
		if p["turnId"] != id {
			return "", errTurn
		}
		itemID, _ := p["itemId"].(string)
		switch msg["method"] {
		case "thread/tokenUsage/updated":
		case "item/agentMessage/delta":
			if active[itemID] != "agentMessage" {
				return "", errTurn
			}
		case "item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded", "item/reasoning/textDelta":
			if active[itemID] != "reasoning" {
				return "", errTurn
			}
		case "item/started", "item/completed":
			item := asObject(p["item"])
			itemID, _ := item["id"].(string)
			kind, _ := item["type"].(string)
			if itemID == "" || finalID != "" || !plainItem(item) ||
				(kind != "userMessage" && kind != "reasoning" && kind != "agentMessage") {
				return "", errTurn
			}
			if msg["method"] == "item/started" {
				if seen[itemID] {
					return "", errTurn
				}
				seen[itemID] = true
				active[itemID] = kind
				continue
			}
			if active[itemID] != kind {
				return "", errTurn
			}
			delete(active, itemID)
			if kind != "agentMessage" || item["phase"] == "commentary" || item["phase"] == "partial_answer" {
				continue
			}
			if item["phase"] != "final_answer" {
				return "", errTurn
			}
			finalID = itemID
			text, _ = item["text"].(string)
		default:
			return "", errTurn
		}
	}
}

// Some server versions repeat the final item in the turn summary. Never
// accept a conflicting second result or a tool item hidden in that summary.
func matchesSummary(turn object, id, text string) bool {
	items, ok := turn["items"].([]any)
	if !ok || len(items) > 1 {
		return false
	}
	if len(items) == 0 {
		return true
	}
	item := asObject(items[0])
	return plainItem(item) && item["type"] == "agentMessage" && item["id"] == id && item["phase"] == "final_answer" && item["text"] == text
}

func plainItem(item object) bool {
	return item["questions"] == nil && item["memoryCitation"] == nil
}
