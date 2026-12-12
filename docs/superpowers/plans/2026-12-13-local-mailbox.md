# Local mailbox implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox syntax (`- [ ]`) for tracking.

**Completed locally on 13 December 2026.** The five task commits run from `1f7b8c4` through `7a45f48`. The [roadmap](../../roadmap/README.md) tracks the separate pilot.

**Goal:** Prove that a simulated pair can send, retrieve and acknowledge a message across a restart without duplicating it or granting the wrong client access.

**Architecture:** A Go store owns SQLite transactions and the pending inbox. A single HTTP handler derives the principal from a test fixture and exposes five operations. Two loopback clients exercise the handler without a deployed server or real credentials.

**Tech Stack:** Go, standard library HTTP and testing packages, sqlc, modernc.org/sqlite.

**Spec:** [Local mailbox design](../specs/2026-12-13-local-mailbox-design.md) · [Product context](../specs/2026-12-13-agent-messenger-design.md) · [Roadmap](../../roadmap/README.md)

## Global Constraints

- Use Go, `net/http`, sqlc and `modernc.org/sqlite` with WAL on local disk.
- Run only via `httptest` with temporary storage, synthetic messages and test-only credentials.
- Allow only the fixed pair `a` and `b`. Derive the sender from the credential.
- Keep mailbox and notification credentials separate. Never log credentials or message bodies.
- Persist before notifying. Reading never acknowledges a message.
- Exclude real accounts, deployments, UI, attachments, agent execution and external services.

## Review Focus

1. Simultaneous retries after a lost response must produce one stored ID. Task 1.
2. More than 20 pending items must drain in order without skipping one. Task 2.
3. Forged senders and ambiguous credentials must fail without creating mail. Task 3.
4. A multibyte body at the byte limit must survive intact. Task 3.
5. Cancellation or restart between notification and acknowledgement must leave mail retrievable. Tasks 4 and 5.

---

## File map and conventions

| Path | Responsibility |
| --- | --- |
| `go.mod`, `go.sum`, `sqlc.yaml` | Module and query generation |
| `internal/mailbox/schema.sql`, `queries.sql`, `dbgen/` | Schema, named statements and generated Go package |
| `internal/mailbox/store.go`, `store_test.go` | Commit, deduplication, recipient access and persistence |
| `internal/api/handler.go`, `handler_test.go` | HTTP routing, authentication, limits and wire format |
| `internal/api/wait.go`, `wait_test.go` | Bounded notification-only requests |
| `internal/api/recovery_test.go` | Full restart and reply simulation |

Run from the repository root. Commands use the local RTK wrapper. Check `rtk go version` and `rtk sqlc version` before starting. Use Go 1.27 and sqlc 1.31.1 as the initial development baseline. If sqlc is missing, install the [CLI](https://docs.sqlc.dev/en/v1.31.1/overview/install.html) for development. Use `testing`, `t.TempDir()`, `t.Cleanup` and table tests. Every test named below is a required assertion. Keep commits path-scoped.

### Task 1 · Commit one message per sender and key

**Files:** Create `go.mod`, `go.sum`, `sqlc.yaml`, `internal/mailbox/{schema.sql,queries.sql,store.go,store_test.go,dbgen/}`.

**Interfaces:** Consume a local file path. Produce `Open(path string) (*Store, error)`, `(*Store).Close() error`, `(*Store).Send(ctx context.Context, from, to, key, body string) (id int64, created bool, err error)` and `ErrConflict`.

- [x] Initialize the module with `rtk go mod init agent-messenger`. Add `TestSend`, `TestSendConcurrent` and `TestSendFailure` in package `mailbox`. On a fresh file assert the following cases.

```text
Send(a,b,k,"hi") -> (1,true,nil)
same request after reopen -> (1,false,nil)
same sender and key with "bye" -> errors.Is(err, ErrConflict)
Send(b,a,k,"hi") -> new ID, created
eight concurrent calls with a fresh shared key -> one ID, one created
trigger aborts an insert -> non-nil error, no matching row
```

- [x] Run `rtk go test ./internal/mailbox -run '^TestSend'`. Expect failure because `Open` is missing.
- [x] Add the driver with `rtk go get modernc.org/sqlite`. Use sqlc configuration format version 2 for SQLite, `database/sql` and package `dbgen`. Use an embedded, repeatable schema with integer primary key `id`, required text fields `sender, recipient, request_key, body`, integer `acked` default 0, unique `(sender, request_key)` and index `(recipient, acked, id)`. Generate insert-on-conflict and lookup queries with `rtk sqlc generate`.
- [x] Implement `Open`, `Close` and `Send` in `store.go`. Set `SetMaxOpenConns(1)` and configure WAL on every connection. Verify `PRAGMA journal_mode` returns `wal` after reopening. Use short transactions. Restrict the conflict clause to the unique key. Compare recipient and body inside the transaction. Only a successful commit can return success. In the failure test install a temporary abort trigger using the package-private database handle.
- [x] Run `rtk go mod tidy` and `rtk go test -race ./internal/mailbox -run '^TestSend' -count=3`. Expect a clean pass with no races.
- [x] Commit with `rtk git add -- go.mod go.sum sqlc.yaml internal/mailbox` then `rtk git commit -m "Store retry-safe messages in SQLite" -- go.mod go.sum sqlc.yaml internal/mailbox`.

### Task 2 · Make retrieval and acknowledgement recipient-specific

**Files:** Modify `internal/mailbox/{store.go,store_test.go,queries.sql,dbgen/}`.

**Interfaces:** Consume Task 1's `*Store`. Add `Header{ID int64, From string}`, `Message{ID int64, From string, Body string}` and `ErrNotFound`. Store methods are `Pending(ctx context.Context, recipient string) ([]Header, error)`, `Read(ctx context.Context, recipient string, id int64) (Message, error)` and `Ack(ctx context.Context, recipient string, id int64) error`.

- [x] Write `TestPending`, `TestRecipient` and `TestAck`. Use fresh stores for each test.

```text
21 sends A→B -> Pending(b) IDs 1..20, Pending(a) empty
Ack(b,1) -> Pending(b) IDs 2..21
Read(a,1), Ack(a,1), Read(b,999), Ack(b,999) -> ErrNotFound
Read(b,1) twice before Ack -> same body, still pending
Ack(b,1) twice -> nil both times, Read(b,1) still succeeds
retry original send after Ack -> original ID, pending stays empty
```

- [x] Run `rtk go test ./internal/mailbox -run 'Test(Pending|Recipient|Ack)'`. Expect missing recipient operations.
- [x] Add recipient-filtered queries. Select only ID and sender in `Pending`, ordered by ID with limit 20. Scope both read and acknowledgement by recipient and ID. Repeated acknowledgements by the recipient succeed. Regenerate with `rtk sqlc generate`.
- [x] Implement the store methods, mapping missing rows to `ErrNotFound`. Return a non-nil empty slice on an empty inbox. Verify with `rtk go test -race ./internal/mailbox`. Expect all store tests to pass.
- [x] Commit with `rtk git add -- internal/mailbox` then `rtk git commit -m "Separate reading mail from acknowledging delivery" -- internal/mailbox`.

### Task 3 · Enforce identity and the message API

**Files:** Create `internal/api/handler.go` and `internal/api/handler_test.go`.

**Interfaces:** Consume the Task 1–2 store and errors. Define `Principal{Agent string, WaitOnly bool}`, `Timing{Interval, Timeout time.Duration}` and `New(store *mailbox.Store, tokens map[string]Principal, timing Timing) http.Handler`. Construct four distinct fixture tokens in test files only. Add the wait route in Task 4.

- [x] Write `TestMailboxHTTP` for the four non-wait routes. Assert exact JSON keys, response codes, empty error bodies, JSON and cache headers in the [HTTP contract](../specs/2026-12-13-local-mailbox-design.md#local-http-contract). Check both directions, a repeated send, conflict, repeated ack, empty inbox, 404 for a sender, and 500 on a closed store. Capture logs and assert that synthetic bearer tokens and message bodies never appear.
- [x] Add `TestMailboxAuth` and `TestMailboxInput` with the cases below. Assert no unauthorized request mutates the inbox.

```text
missing, empty, malformed, duplicate or unknown bearer -> 401
wait-only token on each mailbox route -> 403
sender field, extra field, repeated field, wrong case, two JSON values, malformed JSON -> 400
self, unknown or empty destination, whitespace-only body -> 400
key lengths 0/1/64/65 -> 400/201/201/400, key "x!" -> 400
"é" repeated 2048 times -> 201 and byte-identical read
same body plus one byte -> 400, request of 16385 bytes -> 413
ID "x", "0", "-1" or overflowing int64 -> 400
```

- [x] Run `rtk go test ./internal/api -run '^TestMailbox'`. Expect missing handler types.
- [x] Implement the four routes with `http.ServeMux`, scoped authentication and `Cache-Control: no-store`. Use `http.MaxBytesReader` and enforce the size limit before decoding. Walk object keys with `json.Decoder.Token` to reject unknown, repeated and incorrectly cased fields. Require EOF after the object. Validate before writing. Map storage errors to the contract. Encode response fields explicitly to keep bodies out of metadata.
- [x] Run `rtk go test -race ./internal/...`. Expect all tests to pass.
- [x] Commit with `rtk git add -- internal/api` then `rtk git commit -m "Authenticate local mailbox requests and enforce the wire contract" -- internal/api`.

### Task 4 · Detect pending mail without disclosing it

**Files:** Modify `internal/api/handler.go`. Create `internal/api/wait.go` and `internal/api/wait_test.go`.

**Interfaces:** Consume `Pending`, `Timing` and the scoped authentication in Task 3. Expose `GET /v1/wait`. Use a private helper `wait(ctx context.Context, store *mailbox.Store, agent string, timing Timing) (bool, error)`.

- [x] Write `TestWait` and `TestWaitCancel`. Exercise an initially empty wait, a send during a wait, an already pending message, a cancelled request and a failed query. Synchronize the concurrent case with a channel or deterministic clock. Bound all goroutine joins. Verify that a failed insert leaves an empty wait at 204.

```text
mailbox credential -> 403, unknown token -> 401
no mail by timeout -> 204, failed query -> 500
pending for b -> b receives only {"pending":true}, a times out
discard the response -> a second wait for b still returns true
cancel -> helper exits with context.Canceled, subsequent send and read succeed
after ack -> 204 on timeout
```

- [x] Run `rtk go test ./internal/api -run '^TestWait'`. Expect missing wait helper or route.
- [x] Implement the helper with an immediate check, bounded timer and cancellation. Release the DB connection before waiting. Stop timers on exit. Authenticate the wait-only scope and use the same error policy as Task 3.
- [x] Run `rtk go test -race ./internal/api -run '^TestWait' -count=5`. Expect five passes with no blocked callers.
- [x] Commit with `rtk git add -- internal/api` then `rtk git commit -m "Add a cancellable notification-only wait endpoint" -- internal/api`.

### Task 5 · Prove the full exchange across two restarts

**Files:** Create `internal/api/recovery_test.go`. Update `README.md` and `docs/roadmap/README.md` after verification.

**Interfaces:** Consume only `mailbox.Open`, `Close`, `api.New` and the five HTTP routes. No production API additions.

- [x] Write `TestRecovery` in package `api_test` with two `httptest` clients, a temporary file and a test-only `restart()` closure. Use a different new database file on each restart as a temporary negative control.

```text
A sends, B waits, lists and reads -> keep the committed ID
restart before ack -> B lists exactly that ID and reads the same body
A retries -> original ID, B acknowledges twice -> 204 each
restart after ack -> B has zero pending
B sends a reply -> only A can read and acknowledge it
```

- [x] Run `rtk go test ./internal/api -run '^TestRecovery$' -v`. Expect a missing ID after the first restart with the fresh file. Do not commit the control.
- [x] Change the fixture to reopen the same file after closing each server and store. Use new clients after every restart. If recovery still fails, fix the responsible component under its own regression test.
- [x] Run `rtk sqlc generate`, `rtk git diff --exit-code -- internal/mailbox/dbgen`, `rtk go vet ./...`, `rtk go test ./...` and `rtk go test -race ./... -count=3`. Expect no generated drift, no vet diagnostics, all tests passing and no races.
- [x] Record the commands, results and local-only limitations in the README and Phase 1A checklist. After commit, record the revision in the next roadmap update. Leave Phase 1B unverified.
- [x] Commit with `rtk git add -- internal/api/recovery_test.go README.md docs/roadmap/README.md` then `rtk git commit -m "Verify local delivery across restarts in both directions" -- internal/api/recovery_test.go README.md docs/roadmap/README.md`.

**Stop at local evidence.** Review the diff and test output against Phase 1A. Prepare a separate pilot access design before any deployment or live account connection.
