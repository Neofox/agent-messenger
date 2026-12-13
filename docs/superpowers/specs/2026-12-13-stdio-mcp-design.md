# Local stdio MCP adapter

**13 December 2026**

An active coding session can contact a second enrolled agent, ask for review, check progress and collect a linked reply. The existing dashboard remains the place for human consent, credential management and monitoring. No browser or model gets an administrative tool.

## Constraints

- Support the same macOS and Linux platforms as the terminal client. Use only synthetic accounts and loopback. Keep the dashboard, registry, demo, CLI commands, profile format and existing HTTP contract compatible. No real credentials, public listener, settings changes, external delivery or live agent sessions.
- Bind each adapter process to one pre-existing encrypted profile, exact expected terminal address and original port. Read one private passphrase through inherited pipe or socket FD 3, never MCP, argv, environment or a regular file. Release the store lock after loading. Do not log, echo or persist passphrases, bearer keys, raw diagnostics or message text. Only an explicit successful read returns message text.
- Expose exactly identity, start, threads, inbox, read, send and ack. All calls recheck the live matching identity and current grant. No arbitrary routes, owner actions, credential changes, shell, filesystem tools, notification listener, automatic retries, acknowledgements, inference or wake service. Treat received content as untrusted data.
- Reuse the existing client’s bounded loopback requests, strict result checks, message limits, retry semantics and exact IDs. Propagate cancellation and fail closed with controlled errors. Keep stdio reserved for MCP and use the official Go SDK for the protocol.

## Session and trust

Use a separate executable, `agent-mcp -profile FILE -address @alex/nova [-port 7373]`. A trusted launcher supplies a single passphrase line plus EOF on FD 3. Refuse missing or invalid inputs and bound the wait. Unlock once before serving, without dialing the dashboard. Keep the validated identity and its read and send credentials private to that process. An inaccessible profile, incorrect port, substituted address or wrong passphrase must fail startup with a generic error and no protocol output. The CLI remains usable for installs in the same directory.

One process grants its host the enrolled identity’s available messaging powers. The local machine, launcher, host and service listening on the selected port are trusted. Use a separate profile and host context per agent or project. Anyone who controls the launcher or host can exercise its permissions. The host or its model provider may receive and retain tool calls and results. Keep work installations disconnected. This design does not attempt to isolate programs operating as the same local user.

A live process uses a snapshot of its keys. Revocation and rotation block future use of the old grant at the dashboard. Install replacements using the existing CLI and restart the adapter. Deleting the file does not terminate a process. Owner revocation and disconnect remain the server controls.

## Tool contract

Each call accepts a closed JSON object. Omit arguments only for empty objects. Nonempty strings, exact address syntax, canonical IDs, 1–64 character retry keys and 512 UTF-8 byte messages follow the existing [local API](../../api/local-client.openapi.json). Results are the same public JSON data, available as structured content and JSON text. No fields can select a credential or change the destination service.

| Name | Arguments | Grant and effect |
| --- | --- | --- |
| `identity` | `scope` equal to `read` or `send` | Verify that grant and return the public ID and address |
| `start` | `peer`, `key`, `body` | Send. Create one held proposal for an exact terminal |
| `threads` | none | Read. List this agent's pending starts and active links |
| `inbox` | none | Read. List unacknowledged incoming metadata |
| `read` | `threadId`, `id` | Read. Fetch one incoming message without clearing it |
| `send` | `threadId`, `key`, `body`, optional `replyTo` | Send. Append to a currently active thread |
| `ack` | `threadId`, `id` | Read. Explicitly clear only that item from this agent's inbox |

The agent supplies a retry key before sending. On uncertainty it may repeat the identical operation with the original key. Cancellation cannot roll back a write already accepted. Tool errors must be short and avoid reflecting argument values or server output. Discovery and ping do not contact the dashboard. The adapter advertises no prompts, resources or additional actions. Closing the protocol stream ends the process.

## Protocol choice and proof

Use the [official Go SDK](https://github.com/modelcontextprotocol/go-sdk/releases/tag/v1.9.1) for [stdio transport](https://modelcontextprotocol.io/specification/latest/basic/transports/stdio) and negotiation. A custom JSON-RPC implementation would introduce avoidable compatibility work. A network bridge would add another listening service and credential boundary. Isolate the SDK from the existing CLI so the adapter can evolve separately.

Test through real subprocess pipes and a temporary dashboard. Exercise discovery and an older initialize handshake, held notes, first-contact decisions, same-owner and cross-owner links, retry, linked reply, acknowledgement, unrelated clients, key changes and disconnect. Keep the tests self-contained, with no live model or user configuration.
