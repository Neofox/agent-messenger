package dashboard

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"agent-messenger/internal/clientapi"
	"agent-messenger/internal/inbox"
	"agent-messenger/internal/sharing"
)

type contractObject = map[string]any

func contractAt(t *testing.T, root contractObject, path ...string) contractObject {
	t.Helper()
	node := root
	for _, key := range path {
		var ok bool
		if node, ok = node[key].(contractObject); !ok {
			t.Fatalf("missing contract object %s", strings.Join(path, "/"))
		}
	}
	return node
}

func loadClientContract(t *testing.T) contractObject {
	t.Helper()
	data, err := os.ReadFile("../../docs/api/local-client.openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc contractObject
	if json.Unmarshal(data, &doc) != nil || doc["openapi"] != "3.1.1" {
		t.Fatal("invalid client contract")
	}
	return doc
}

func TestClientContract(t *testing.T) {
	doc := loadClientContract(t)
	paths := contractAt(t, doc, "paths")
	scopes := map[string][]any{
		"tasks": {"read"}, "task-inbox": {"read"}, "task-request": {"send"}, "task-update": {"send"},
		"approval-request": {"send"}, "approval-execute": {"send"},
		"group-share": {"send"}, "group-shares": {"read"}, "group-fetch": {"read"}, "group-unshare": {"send"},
		"share": {"send"}, "shares": {"read"}, "fetch": {"read"}, "unshare": {"send"},
		"history": {"read"}, "sent": {"read"}, "runner-item": {"read"}, "runner-reply": {"send"},
		"groups": {"read"}, "group-start": {"send"}, "group-send": {"send"},
		"group-inbox": {"read"}, "group-history": {"read"}, "group-read": {"read"}, "group-ack": {"read"},
		"start": {"send"}, "threads": {"read"}, "counts": {"read"}, "wait": {"listen"},
		"claim": {}, "identity": {"read", "send", "listen"},
		"inbox": {"read"}, "read": {"read"}, "ack": {"read"}, "send": {"send"},
	}
	if contractAt(t, doc, "info")["version"] != "8.2.0" || len(paths) != len(scopes) {
		t.Fatal("unexpected client version or route count")
	}
	if clientapi.Scope("unknown") != "" {
		t.Fatal("unknown operations must not select a credential")
	}
	ids := map[string]bool{}
	for route, allowed := range scopes {
		var fixed string
		if len(allowed) == 1 {
			fixed = allowed[0].(string)
		}
		if got := clientapi.Scope(route); got != fixed {
			t.Errorf("%s selected %q, want %q", route, got, fixed)
		}
		path := contractAt(t, paths, "/api/client/"+route)
		op := contractAt(t, path, "post")
		id, _ := op["operationId"].(string)
		if len(path) != 1 || id == "" || ids[id] {
			t.Fatalf("%s needs a unique POST operation", route)
		}
		ids[id] = true
		security := []any{}
		if route != "claim" {
			security = append(security, contractObject{"clientKey": []any{}})
		}
		if !reflect.DeepEqual(op["security"], security) || !reflect.DeepEqual(op["x-scopes"], allowed) {
			t.Fatalf("wrong client permissions for %s", route)
		}
	}
}

func contractRef(t *testing.T, doc, ref contractObject, section string) contractObject {
	t.Helper()
	path, _ := ref["$ref"].(string)
	name, ok := strings.CutPrefix(path, "#/components/"+section+"/")
	if !ok || name == "" {
		t.Fatalf("expected local reference to %s", section)
	}
	return contractAt(t, doc, "components", section, name)
}

func checkContractRefs(t *testing.T, doc contractObject, value any) {
	switch v := value.(type) {
	case contractObject:
		if _, ok := v["$ref"]; ok {
			path, _ := v["$ref"].(string)
			parts := strings.Split(path, "/")
			if len(parts) != 4 || parts[0] != "#" || parts[1] != "components" {
				t.Fatal("expected local component reference")
			}
			contractAt(t, doc, parts[1:]...)
		}
		for _, child := range v {
			checkContractRefs(t, doc, child)
		}
	case []any:
		for _, child := range v {
			checkContractRefs(t, doc, child)
		}
	}
}

func clientContractSchema(t *testing.T, doc, message contractObject) contractObject {
	t.Helper()
	content := contractAt(t, message, "content")
	if len(content) != 1 {
		t.Fatal("expected JSON only")
	}
	return contractRef(t, doc, contractAt(t, content, "application/json", "schema"), "schemas")
}

func TestClientContractPatterns(t *testing.T) {
	doc := loadClientContract(t)
	for schema, pattern := range map[string]string{
		"GroupName": clientapi.NamePattern, "Address": clientapi.AddressPattern,
		"RecordId": clientapi.IDPattern, "Token32": clientapi.TokenPattern,
		"RetryKey": clientapi.RetryKeyPattern, "ReservationSlot": clientapi.SlotPattern,
	} {
		if contractAt(t, doc, "components", "schemas", schema)["pattern"] != pattern {
			t.Errorf("client and OpenAPI disagree on %s", schema)
		}
	}
}

func TestClientContractLinkPeers(t *testing.T) {
	doc := loadClientContract(t)
	response := func(route string) contractObject {
		return clientContractSchema(t, doc, contractAt(t, doc, "paths", "/api/client/"+route, "post", "responses", "200"))
	}
	start := response("start")
	listed := contractRef(t, doc, contractAt(t, response("threads"), "properties", "items", "items"), "schemas")
	if !reflect.DeepEqual(start, listed) {
		t.Fatal("start and threads disagree on link shape")
	}
	address := contractRef(t, doc, contractAt(t, start, "properties", "peer"), "schemas")
	if !reflect.DeepEqual(address, contractAt(t, doc, "components", "schemas", "Address")) || address["not"] != nil {
		t.Fatal("every enrolled terminal should be an eligible address")
	}
	pattern, _ := address["pattern"].(string)
	for _, owner := range []string{"@jerome/", "@sean/"} {
		for _, name := range []string{"muse", "codex", "gemini", "deepseek", "scout", "reviewer"} {
			if ok, err := regexp.MatchString(pattern, owner+name); err != nil || !ok {
				t.Errorf("valid address excluded: %s%s", owner, name)
			}
		}
	}
}

func TestClientContractHTTP(t *testing.T) {
	doc := loadClientContract(t)
	checkContractRefs(t, doc, doc)
	servers, _ := doc["servers"].([]any)
	if len(servers) != 1 {
		t.Fatal("expected one local server")
	}
	server, _ := servers[0].(contractObject)
	if server["url"] != "http://localhost:{port}" || contractAt(t, server, "variables", "port")["default"] != "7373" {
		t.Fatal("incorrect local authority")
	}
	scheme := contractAt(t, doc, "components", "securitySchemes", "clientKey")
	if scheme["type"] != "http" || scheme["scheme"] != "bearer" {
		t.Fatal("expected HTTP bearer")
	}
	marker := contractAt(t, doc, "components", "parameters", "ClientMarker")
	schema := contractAt(t, marker, "schema")
	if marker["name"] != "X-Agent-Client" || marker["in"] != "header" || marker["required"] != true || schema["type"] != "string" || schema["const"] != "1" {
		t.Fatal("incorrect client marker")
	}
	for path := range contractAt(t, doc, "paths") {
		op := contractAt(t, doc, "paths", path, "post")
		if !reflect.DeepEqual(op["parameters"], []any{contractObject{"$ref": "#/components/parameters/ClientMarker"}}) {
			t.Fatal("expected client marker on every request")
		}
		req := contractAt(t, op, "requestBody")
		limit := 4096
		if path == "/api/client/share" || path == "/api/client/group-share" {
			limit = sharing.MaxWire
		}
		if req["required"] != true || req["x-maxBytes"] != float64(limit) {
			t.Fatal("expected required request with raw byte limit")
		}
		clientContractSchema(t, doc, req)
		responses := contractAt(t, op, "responses")
		codes := []string{"200", "400", "403", "404", "405", "500"}
		if path != "/api/client/claim" {
			codes = append(codes, "401")
		}
		if len(responses) != len(codes) {
			t.Fatal("unexpected client response count")
		}
		for _, code := range codes {
			response := contractAt(t, responses, code)
			if code == "200" {
				clientContractSchema(t, doc, response)
			} else {
				response = contractRef(t, doc, response, "responses")
				if _, ok := response["content"]; ok {
					t.Fatal("client errors must be bodyless")
				}
			}
			cache := contractRef(t, doc, contractAt(t, response, "headers", "Cache-Control"), "headers")
			if cache["required"] != true || contractAt(t, cache, "schema")["const"] != "no-store" {
				t.Fatal("expected no-store")
			}
			if code == "405" {
				allow := contractAt(t, response, "headers", "Allow")
				if allow["required"] != true || contractAt(t, allow, "schema")["const"] != "POST" {
					t.Fatal("wrong Allow header")
				}
			}
		}
	}
}

// Compare the fields actually exchanged with the closed shapes in the document.
func checkContractFields(t *testing.T, doc, schema, data contractObject, optional ...string) {
	t.Helper()
	props := contractAt(t, schema, "properties")
	required, _ := schema["required"].([]any)
	if schema["type"] != "object" || schema["additionalProperties"] != false || data == nil {
		t.Fatal("expected a closed JSON object")
	}
	wantRequired := len(props)
	for _, field := range optional {
		if props[field] == nil {
			t.Fatalf("missing optional field %s", field)
		}
		wantRequired--
	}
	if len(required) != wantRequired {
		t.Fatal("unexpected required field count")
	}
	for name, value := range data {
		field := contractAt(t, props, name)
		if _, ok := field["$ref"]; ok {
			field = contractRef(t, doc, field, "schemas")
		}
		if name == "replyTo" && !slices.Contains(optional, "replyTo") || name == "audience" && data["state"] != nil {
			choices := []any{contractObject{"const": ""}, contractObject{"$ref": "#/components/schemas/RecordId"}}
			if !reflect.DeepEqual(field["oneOf"], choices) {
				t.Fatal("unexpected nullable ID alternatives")
			}
			if value == "" {
				continue
			}
			field = contractAt(t, doc, "components", "schemas", "RecordId")
		}
		switch {
		case name == "members" || name == "peers":
			addresses, ok := value.([]any)
			address := contractRef(t, doc, contractAt(t, field, "items"), "schemas")
			if !ok || len(addresses) == 0 || field["type"] != "array" || field["uniqueItems"] != true || !reflect.DeepEqual(address, contractAt(t, doc, "components", "schemas", "Address")) {
				t.Fatal("expected unique address array")
			}
		case name == "pending" || name == "enabled":
			if _, ok := value.(bool); !ok || field["type"] != "boolean" {
				t.Fatal("expected pending indicator")
			}
		case name == "maxDepth":
			n, ok := value.(float64)
			if !ok || n < 1 || n > clientapi.MaxReplyDepth || float64(int(n)) != n || field["type"] != "integer" ||
				field["minimum"] != float64(1) || field["maximum"] != float64(clientapi.MaxReplyDepth) {
				t.Fatal("expected bounded reply depth")
			}
		case name == "remaining" || name == "unread" || name == "direct" || name == "group":
			n, ok := value.(float64)
			if !ok || n < 0 || float64(int(n)) != n || field["type"] != "integer" || field["minimum"] != float64(0) {
				t.Fatal("expected a nonnegative integer count")
			}
		case name == "items":
			items, ok := value.([]any)
			if !ok || field["type"] != "array" {
				t.Fatal("expected metadata array")
			}
			if slices.Contains(optional, "next") && (field["maxItems"] != float64(25) || len(items) > 25) {
				t.Fatal("expected at most 25 metadata entries")
			}
			var record contractObject
			var optionalFields []string
			var runner bool
			if itemSchema, ok := field["items"].(contractObject); ok {
				record = contractRef(t, doc, itemSchema, "schemas")
				switch itemSchema["$ref"] {
				case "#/components/schemas/RunnerItem":
					runner = true
					optionalFields = []string{"deadline"}
					if field["maxItems"] != float64(1) || len(items) > 1 {
						t.Fatal("expected at most one runner item")
					}
				case "#/components/schemas/HistoryItem", "#/components/schemas/GroupItem":
					optionalFields = []string{"attachment"}
				case "#/components/schemas/Task", "#/components/schemas/TaskInboxItem":
					optionalFields = []string{"approval"}
				}
			} else {
				choices := []any{
					contractObject{"items": contractObject{"$ref": "#/components/schemas/Metadata"}},
					contractObject{"items": contractObject{"$ref": "#/components/schemas/ContactReceipt"}},
				}
				if !reflect.DeepEqual(field["anyOf"], choices) {
					t.Fatal("expected homogeneous message or receipt pages")
				}
				name := "Metadata"
				if len(items) > 0 && items[0].(contractObject)["kind"] == "contact_approved" {
					name = "ContactReceipt"
				} else {
					optionalFields = []string{"attachment"}
				}
				record = contractAt(t, doc, "components", "schemas", name)
			}
			for _, item := range items {
				entry, _ := item.(contractObject)
				checkContractFields(t, doc, record, entry, optionalFields...)
				if _, ok := entry["body"]; ok && !runner {
					t.Fatal("message text in metadata")
				}
			}
		default:
			text, ok := value.(string)
			if !ok || text == "" || field["type"] != "string" {
				t.Fatal("expected nonempty string field")
			}
			if name == "body" || name == "result" {
				if field["x-maxUtf8Bytes"] != float64(512) || len(text) > 512 {
					t.Fatal("incorrect UTF-8 byte limit")
				}
			} else if fixed, ok := field["const"]; ok {
				if text != fixed {
					t.Fatal("wrong constant")
				}
			} else if options, ok := field["enum"].([]any); ok {
				if !slices.Contains(options, value) {
					t.Fatal("undocumented field value")
				}
			} else {
				pattern, _ := field["pattern"].(string)
				if match, err := regexp.MatchString(pattern, text); pattern == "" || err != nil || !match {
					t.Fatal("field outside documented format")
				}
			}
		}
	}
	for name := range props {
		mandatory := !slices.Contains(optional, name)
		if slices.Contains(required, any(name)) != mandatory || mandatory && data[name] == nil {
			t.Fatal("required fields differ from exchange")
		}
	}
}

func contractExchange(t *testing.T, h handler) func(*http.Request) contractObject {
	t.Helper()
	doc := loadClientContract(t)
	return func(r *http.Request) contractObject {
		t.Helper()
		op := contractAt(t, doc, "paths", r.URL.Path, "post")
		raw, err := io.ReadAll(r.Body)
		var input, output contractObject
		if err != nil || json.Unmarshal(raw, &input) != nil {
			t.Fatal("bad request fixture")
		}
		requestSchema := clientContractSchema(t, doc, contractAt(t, op, "requestBody"))
		var optionalRequest, optionalResponse []string
		switch r.URL.Path {
		case "/api/client/runner-item":
			optionalRequest = []string{"id", "after", "maxDepth"}
		case "/api/client/task-update":
			optionalRequest = []string{"result"}
		case "/api/client/wait":
			optionalRequest = []string{"cursor"}
		case "/api/client/group-inbox", "/api/client/task-inbox":
			optionalRequest, optionalResponse = []string{"after"}, []string{"next"}
		case "/api/client/history", "/api/client/group-history":
			optionalRequest, optionalResponse = []string{"before"}, []string{"next"}
		case "/api/client/read", "/api/client/sent", "/api/client/group-read":
			optionalResponse = []string{"attachment"}
		case "/api/client/send":
			optionalRequest = []string{"replyTo", "type"}
		case "/api/client/group-send":
			optionalRequest = []string{"replyTo"}
		case "/api/client/inbox":
			optionalRequest, optionalResponse = []string{"view", "after"}, []string{"next"}
		}
		checkContractFields(t, doc, requestSchema, input, optionalRequest...)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		w := checkResponse(t, h, r, 200)
		if w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &output) != nil {
			t.Fatal("expected JSON result")
		}
		responseSchema := clientContractSchema(t, doc, contractAt(t, op, "responses", "200"))
		checkContractFields(t, doc, responseSchema, output, optionalResponse...)
		return output
	}
}

func TestInboxViewContract(t *testing.T) {
	doc := loadClientContract(t)
	op := contractAt(t, doc, "paths", "/api/client/inbox", "post")
	request := clientContractSchema(t, doc, contractAt(t, op, "requestBody"))
	view := contractAt(t, request, "properties", "view")
	values, ok := view["enum"].([]any)
	if !ok || view["default"] != "all" || len(values) != len(inbox.Views()) {
		t.Fatal("incorrect inbox views or default")
	}
	for _, name := range inbox.Views() {
		if !slices.Contains(values, any(name)) {
			t.Fatalf("missing view %q", name)
		}
	}
}

func TestClientInboxPages(t *testing.T) {
	h, _ := accountHandler(t)
	ctx, s := t.Context(), h.service
	a := approvedClient(t, h, "jerome", "a")
	b := approvedClient(t, h, "jerome", "b")
	thread := startContact(t, h, "jerome", a, "@jerome/b", "first")
	var ids []string
	for i := 1; i <= 26; i++ {
		id, err := s.registry.SendDirect(ctx, a.send, thread, fmt.Sprint(i), "private", "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	post := contractExchange(t, h)
	first := post(clientRequest("inbox", b.read, "{}"))
	items := first["items"].([]any)
	if len(items) != 25 || first["remaining"] != float64(2) || first["next"] != ids[23] || items[24].(contractObject)["id"] != first["next"] {
		t.Fatal("expected first 25 items and the last ID as the continuation")
	}
	after := fmt.Sprintf(`{"after":%q}`, ids[23])
	checkResponse(t, h, clientRequest("inbox", a.read, after), 403)
	checkResponse(t, h, clientRequest("inbox", b.read, `{"after":"AAAAAAAAAAAAAAAAAAAAAA"}`), 403)
	post(clientRequest("ack", b.read, fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, ids[23])))
	last := post(clientRequest("inbox", b.read, after))
	items = last["items"].([]any)
	if len(last) != 2 || last["remaining"] != float64(0) || len(items) != 2 ||
		items[0].(contractObject)["id"] != ids[24] || items[1].(contractObject)["id"] != ids[25] {
		t.Fatal("last page after acknowledging the cursor")
	}
	if err := s.registry.DecidePair(ctx, s.tokens["jerome"], thread, "disconnect"); err != nil {
		t.Fatal(err)
	}
	checkResponse(t, h, clientRequest("inbox", b.read, after), 403)
}

func TestClientInboxViews(t *testing.T) {
	h, _ := accountHandler(t)
	ctx, s := t.Context(), h.service
	a := approvedClient(t, h, "jerome", "system")
	b := approvedClient(t, h, "sean", "muse")
	thread := startContact(t, h, "jerome", a, "@sean/muse", "start")
	post := contractExchange(t, h)
	list := func(key, view string, count int) []any {
		t.Helper()
		page := post(clientRequest("inbox", key, fmt.Sprintf(`{"view":%q}`, view)))
		items := page["items"].([]any)
		if len(page) != 2 || page["remaining"] != float64(0) || len(items) != count {
			t.Fatalf("unexpected page for %s", view)
		}
		return items
	}
	for _, view := range []string{"requests", "trusted", "system"} {
		list(a.read, view, 0)
		list(b.read, view, 0)
	}
	if err := s.registry.DecidePair(ctx, s.tokens["sean"], thread, "accept"); err != nil {
		t.Fatal(err)
	}
	notice := list(a.read, "system", 1)[0]
	if !reflect.DeepEqual(notice, contractObject{"kind": "contact_approved", "threadId": thread, "peer": "@sean/muse"}) {
		t.Fatal("unexpected system notice")
	}
	list(a.read, "all", 0)
	list(b.read, "system", 0)
	first := list(b.read, "requests", 1)[0].(contractObject)
	if first["kind"] != "request" || first["origin"] != "trusted" || first["from"] != "@jerome/system" {
		t.Fatal("ordinary peer misclassified")
	}
	for _, m := range []struct{ kind, view, reply string }{{"note", "notes", ""}, {"reply", "replies", first["id"].(string)}} {
		if _, err := s.registry.SendDirect(ctx, a.send, thread, m.kind, "contact_approved", m.reply); err != nil {
			t.Fatal(err)
		}
		if item := list(b.read, m.view, 1)[0].(contractObject); item["kind"] != m.kind || item["replyTo"] != m.reply {
			t.Fatal("incorrect message kind")
		}
	}
	list(b.read, "internal", 0)
	list(b.read, "trusted", 3)
	after := func(view string) *http.Request {
		return clientRequest("inbox", b.read, fmt.Sprintf(`{"view":%q,"after":%q}`, view, first["id"]))
	}
	checkResponse(t, h, after("notes"), 403)
	checkResponse(t, h, after("system"), 403)
	if len(post(after("trusted"))["items"].([]any)) != 2 {
		t.Fatal("missing later messages")
	}
	if err := s.registry.DecidePair(ctx, s.tokens["sean"], thread, "disconnect"); err != nil {
		t.Fatal(err)
	}
	list(a.read, "system", 0)
	list(b.read, "trusted", 0)
	checkResponse(t, h, clientRequest("inbox", a.read, fmt.Sprintf(`{"view":"system","after":%q}`, thread)), 403)
}

func TestClientContractExchange(t *testing.T) {
	h, codes := accountHandler(t)
	a := ownerSession(t, h, "jerome", codes["jerome"])
	post := contractExchange(t, h)
	s, ctx, c := h.service, t.Context(), clientFixture()
	invitation, err := s.registry.Invite(ctx, s.tokens["jerome"], "nova")
	if err != nil {
		t.Fatal("invitation failed")
	}
	claim := post(c.claim("@jerome/nova", invitation))
	id, _ := claim["id"].(string)
	if s.registry.ApproveClient(ctx, s.tokens["jerome"], id, "household") != nil {
		t.Fatal("approval failed")
	}
	for scope, key := range map[string]string{"read": c.read, "listen": c.listen, "send": c.send} {
		r := clientRequest("identity", key, fmt.Sprintf(`{"scope":%q}`, scope))
		r.Header.Set("Content-Type", "application/json; charset=UTF-8")
		if !reflect.DeepEqual(post(r), claim) {
			t.Fatal("identity mismatch")
		}
	}
	inbox := func() []any { return post(clientRequest("inbox", c.read, "{}"))["items"].([]any) }
	peer := approvedClient(t, h, "jerome", "reviewer")
	list := func(key string) []any { return post(clientRequest("threads", key, "{}"))["items"].([]any) }
	start := func() contractObject {
		return post(clientRequest("start", peer.send, `{"peer":"@jerome/nova","key":"first","body":"fixture"}`))
	}
	link := start()
	pair := link["threadId"].(string)
	if link["peer"] != "@jerome/nova" || link["state"] != "pending" || !reflect.DeepEqual(list(peer.read), []any{link}) || len(list(c.read)) != 0 || len(inbox()) != 0 {
		t.Fatal("invalid pending contact")
	}
	proposal := viewAccount(t, h, a, jeromePath, "")
	allowed := viewAccount(t, h, a, actions, proposal.action(`"kind":"allow","threadId":%q`, pair))
	if len(allowed.Clients) != 1 || allowed.Clients[0].Local != "@jerome/reviewer" || allowed.Clients[0].Peer != "@jerome/nova" || allowed.Clients[0].Thread.State != "active" {
		t.Fatal("shared approval failed")
	}
	link["state"] = "active"
	if !reflect.DeepEqual(start(), link) || !reflect.DeepEqual(list(c.read), []any{contractObject{"threadId": pair, "peer": "@jerome/reviewer", "state": "active"}}) {
		t.Fatal("invalid active contact")
	}
	mail := inbox()
	if len(mail) != 1 || mail[0].(contractObject)["from"] != "@jerome/reviewer" {
		t.Fatal("terminal sender missing")
	}
	targetID := mail[0].(contractObject)["id"]
	if post(clientRequest("read", c.read, fmt.Sprintf(`{"threadId":%q,"id":%q}`, pair, targetID)))["from"] != "@jerome/reviewer" {
		t.Fatal("wrong sender on read")
	}
	if s.registry.DecidePair(ctx, s.tokens["jerome"], pair, "disconnect") != nil || len(list(peer.read)) != 0 {
		t.Fatal("disconnect failed")
	}
	muse := approvedClient(t, h, "sean", "muse")
	request := post(clientRequest("start", muse.send, `{"peer":"@jerome/nova","key":"ask","body":"fixture"}`))
	thread := request["threadId"].(string)
	if s.registry.DecidePair(ctx, s.tokens["sean"], thread, "allow") != nil || len(inbox()) != 0 || s.registry.DecidePair(ctx, s.tokens["jerome"], thread, "accept") != nil {
		t.Fatal("unexpected consent state")
	}
	if !reflect.DeepEqual(list(c.read), []any{contractObject{"threadId": thread, "peer": "@sean/muse", "state": "active"}}) {
		t.Fatal("approved cross-owner contact missing")
	}
	items := inbox()
	if len(items) != 1 {
		t.Fatal("missing incoming metadata")
	}
	item := items[0].(contractObject)
	if item["replyTo"] != "" {
		t.Fatal("original incoming message must have an explicit empty replyTo")
	}
	read := fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, item["id"])
	noncanonical := fmt.Sprintf(`{"threadId":%q,"id":"invalid"}`, thread)
	checkResponse(t, h, clientRequest("read", c.read, noncanonical), 403)
	message := post(clientRequest("read", c.read, read))
	if message["body"] != "fixture" {
		t.Fatal("incorrect read result")
	}
	delete(message, "body")
	if !reflect.DeepEqual(message, item) {
		t.Fatal("read metadata differs from inbox")
	}

	// Make a single send land on both byte boundaries. Whitespace is part
	// of the raw JSON, but only decoded UTF-8 bytes count toward text length.
	text := strings.Repeat("🟢", 128)
	send := func(body string, padding int) *http.Request {
		raw := fmt.Sprintf(`{"threadId":%q,"key":"retry","body":%q,"replyTo":%q}`, thread, body, item["id"])
		if padding > 0 {
			raw += strings.Repeat(" ", padding-len(raw))
		}
		return clientRequest("send", c.send, raw)
	}
	checkResponse(t, h, send(text+"x", 0), 400)
	checkResponse(t, h, send(text, 4097), 400)
	linked := post(send(text, 4096))
	if !reflect.DeepEqual(linked, post(send(text, 0))) {
		t.Fatal("retry changed ID")
	}
	checkResponse(t, h, send("changed", 0), 403)
	target := linked["id"].(string)
	replyID, err := s.registry.SendDirect(ctx, muse.send, thread, "reply", "fixture", target)
	if err != nil {
		t.Fatal("incoming reply failed")
	}
	items = inbox()
	if len(items) != 2 || !reflect.DeepEqual(items[0], item) {
		t.Fatal("unexpected inbox after reply")
	}
	reply := items[1].(contractObject)
	if reply["id"] != replyID || reply["replyTo"] != target {
		t.Fatal("incorrect inbox reply target")
	}
	readReply := fmt.Sprintf(`{"threadId":%q,"id":%q}`, thread, replyID)
	result := post(clientRequest("read", c.read, readReply))
	if result["id"] != replyID || result["replyTo"] != target {
		t.Fatal("incorrect read reply target")
	}
	if got := post(clientRequest("ack", c.read, readReply)); !reflect.DeepEqual(got, contractObject{"threadId": thread, "id": replyID}) {
		t.Fatal("incorrect acknowledgement")
	}
	if !reflect.DeepEqual(inbox(), []any{item}) || !reflect.DeepEqual(post(clientRequest("read", c.read, readReply)), result) {
		t.Fatal("acknowledgement changed earlier work or prevented an exact read")
	}
	original := fmt.Sprintf(`{"threadId":%q,"key":"fresh","body":"fixture"}`, thread)
	if post(clientRequest("send", c.send, original))["id"] == linked["id"] {
		t.Fatal("new send reused ID")
	}
	if s.registry.Revoke(ctx, s.tokens["jerome"], id, "send") != nil {
		t.Fatal("revoke failed")
	}
	checkResponse(t, h, send(text, 0), 403)
	post(clientRequest("read", c.read, read))
}

func TestClientContractMedia(t *testing.T) {
	h, _ := accountHandler(t)
	key := clientFixture().send
	request := func() *http.Request {
		return clientRequest("identity", key, `{"scope":"send"}`)
	}
	for _, media := range []string{"text/plain", "application/json; charset=utf-16", "application/json; charset=utf-8; extra=1"} {
		r := request()
		r.Header.Set("Content-Type", media)
		checkResponse(t, h, r, 400)
	}
	r := request()
	r.Header.Set("Content-Encoding", "identity")
	checkResponse(t, h, r, 400)
	r = request()
	r.Trailer = http.Header{"X-Test": {"1"}}
	checkResponse(t, h, r, 400)
	r = request()
	r.Method = "GET"
	if checkResponse(t, h, r, 405).Header().Get("Allow") != "POST" {
		t.Fatal("expected POST in Allow")
	}
}
