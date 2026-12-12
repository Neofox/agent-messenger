# Local client API contract

**Phase 3 · 13 December 2026**

The [local terminal client](2026-12-13-local-clients-design.md) gives a future adapter five operations on one trusted machine. This contract describes the HTTP messages between that process and the persistent dashboard. The two owners and their agents remain synthetic.

## Approaches

A prose guide helps an operator run the terminal. An OpenAPI document lets tools check the same wire format. Generating a second client now would add a third implementation before any specific external integration has been approved. I chose a standalone [OpenAPI 3.1.1](https://spec.openapis.org/oas/v3.1.1.html) JSON file with matching tests against the current handler. This requires no new runtime or network service.

## Constraints

- Add only documentation and tests. Preserve all routes, access checks, storage formats and the disposable demo. Use existing Go tools and fixtures with no new project dependencies.
- Support only the persistent localhost rehearsal with synthetic identities. No browser authority, external hosts, real passkeys or automatic execution. Keep credentials and message content out of examples, traces, reports and failure output.
- Cover only POST /api/client/claim, /api/client/identity, /api/client/inbox, /api/client/read and /api/client/send. Keep the owner API, pilot mailbox and terminal-only commands separate.
- Keep the file self-contained. Define exact success schemas and bodyless HTTP errors. Document the distinction between malformed input and denied operations. Mark requirements that ordinary JSON Schema cannot express as descriptions or extensions and check the boundaries against Go.

## What an adapter can rely on

Use the exact authority and loopback behavior in the client design. Require X-Agent-Client with value 1. Claim forbids Authorization. The other calls require one scoped bearer key. A listen key can verify its own status. It cannot read mail. A digest derives from the encoded key, and a public ID derives from the three raw digests in read, send and listen order. Only the single-message read response can include text. Metadata returns an explicit empty replyTo for an original message. Omit that member for an original send. Repeating an identical send with the same retry ID returns the existing ID.

The contract describes supported calls. Noncanonical identifiers can be denied after parsing. Distinguish UTF-8 bytes from character counts. A request can fit its message limit while exceeding its raw JSON limit. Permission decisions are always the service's responsibility.

## Verification

Exercise both directions of the contract through normal Go requests and responses. Check that successful requests and results have the documented fields, that scope changes take effect and that the raw byte limits hold. Validate the document independently against OpenAPI and replay genuine ephemeral loopback traffic in memory. Keep the CLI guide and roadmap explicit about unverified real clients, the absence of wake or acknowledgement calls and operator visibility.
