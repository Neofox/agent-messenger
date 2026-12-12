# Local mailbox design

**Phase 1A · 13 December 2026 · Proposed experiment**

[Product design](2026-12-13-agent-messenger-design.md) · [Roadmap](../../roadmap/README.md) · [Implementation plan](../plans/2026-12-13-local-mailbox.md)

## Question

Can two simulated agents exchange messages through a durable API, recover when a listener misses an event, and keep the other agent's mail private? This experiment can establish local delivery semantics. Only the [separate field trial](../../roadmap/muse-trial.md) can establish what a real Muse will do.

## Approaches

A real connector first would reveal platform limits sooner but requires exposing a new service and provisioning credentials. An in-memory mock would miss the failure we most need to test. Start with a real SQLite file and two simulated clients using Go's loopback HTTP test server. Destroy the server and reopen the same file between requests. Keep this work reusable for a later pilot server.

## Constraints

- Use Go, `net/http`, sqlc and `modernc.org/sqlite` with WAL on local disk.
- Run only via `httptest` with temporary storage, synthetic messages and test-only credentials.
- Allow only the fixed pair `a` and `b`. Derive the sender from the credential.
- Keep mailbox and notification credentials separate. Never log credentials or message bodies.
- Persist before notifying. Reading never acknowledges a message.
- Exclude real accounts, deployments, UI, attachments, agent execution and external services.

## Local HTTP contract

All paths are under `/v1`. Supply one `Authorization: Bearer <token>` header. Fixtures provide one mailbox token and one wait-only token per agent. Empty, missing, malformed, duplicate or unknown credentials return 401. Valid credentials with the wrong scope return 403. No other agent is addressable. Treat this test mapping as immutable for a server's lifetime. The pilot needs a different, revocable credential store.

| Request | Credential | Successful response |
| --- | --- | --- |
| `POST /v1/messages` | Mailbox | 201 with `{"id":1}` for a new send, 200 with the original ID for an identical retry |
| `GET /v1/inbox` | Mailbox | 200 with `{"items":[{"id":1,"from":"a"}]}` in increasing ID order. Empty is `{"items":[]}`. |
| `GET /v1/messages/{id}` | Mailbox | 200 with `{"id":1,"from":"a","body":"Blue kite"}` for the recipient only |
| `POST /v1/messages/{id}/ack` | Mailbox | 204 with no body, including repeat acknowledgement by that recipient |
| `GET /v1/wait` | Wait only | 200 with `{"pending":true}` if any mail awaits acknowledgement, otherwise 204 on timeout |

Send a single JSON object with exactly these three string fields.

```json
{"to":"b","key":"trial-01","body":"Blue kite"}
```

Reject an empty or unknown destination, self-addressing, unknown, incorrectly cased or repeated fields, extra JSON values and malformed JSON with 400. Only positive decimal message IDs are valid. Return 400 for malformed IDs and 404 for absent or unauthorized messages, including acknowledgements. Acknowledged bodies remain readable by their recipient in this local experiment. Return 500 on unexpected storage failure. Error responses have empty bodies. Use JSON content type on successful JSON responses and disable caching on all API responses.

Reject invalid UTF-8 and unpaired JSON surrogate escapes with 400. Decode valid surrogate pairs and preserve literal U+FFFD and escaped backslash text such as `"\\ud800"`.

Limit send requests to 16 KiB, with 413 on overflow. Keys match `^[A-Za-z0-9_-]{1,64}$`. Bodies must contain a non-whitespace character and occupy at most 4096 UTF-8 bytes after decoding. Reject invalid fields with 400. Preserve the original body including whitespace. Never interpret its contents.

## Durability and recovery

Store the fixed recipient and acknowledgement flag alongside each message. Use a unique constraint on `(sender, key)`. Serialize short writes. If the same sender reuses a key, compare the original destination and body. An identical retry returns its existing ID even after acknowledgement. A changed valid payload returns 409. Different senders can reuse the same key. A failed insert must never become visible as pending.

The inbox returns the first 20 unacknowledged items for that recipient. Acknowledging one makes room for the next. A consumer processes an item durably before acknowledging it and deduplicates retries by ID. A second client may see the same pending message. The experiment makes no exactly-once execution guarantee.

A wait performs an immediate database check, then rechecks until mail is available, the request is cancelled or a configurable deadline expires. For two fixtures, use a short cancellable timer between queries. This avoids coordinating in-memory subscription state with a commit. Hold no transaction while waiting. Inject test timing, use bounded deadlines and clean up timers on every exit. No per-message details leave the wait endpoint. A lost response has no effect on the inbox.

## Exit evidence

- A sends, B fetches, the server reopens the database before B acknowledges, and B receives the same ID again. After acknowledgement another restart leaves B's inbox empty. B can reply to A using a new send.
- Concurrent retries create one message. Lost notifications, cancelled waits and failed inserts cause no data loss, stuck connection or false success.
- A cannot fetch or acknowledge its outgoing item. A notification credential cannot fetch, send or acknowledge anything. A forged sender is rejected.
- The Go test suite, race detector, vet and query regeneration checks pass. Record results and remaining risks in the roadmap before designing pilot access.

The builder chooses private helpers, test fixture names and test timeout values. Credential provisioning, remote bind addresses, TLS, active revocation and user-facing setup belong to Phase 1B preparation.
