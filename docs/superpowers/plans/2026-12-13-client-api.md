# Local client API contract implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give future local adapters one tested, machine-readable description of the terminal client's five HTTP operations.

**Architecture:** A self-contained OpenAPI file records the accepted protocol. Tests in the dashboard package exercise the existing handler and guard against drift. No running service or public endpoint is added.

**Tech Stack:** Go 1.27.4, encoding/json/v2, httptest, SQLite, OpenAPI 3.1.1 JSON and Markdown.

**Spec:** [Local client API contract](../specs/2026-12-13-client-api-design.md)

## Global Constraints

- Add only documentation and tests. Preserve all routes, access checks, storage formats and the disposable demo. Use existing Go tools and fixtures with no new project dependencies.
- Support only the persistent localhost rehearsal with synthetic identities. No browser authority, external hosts, real passkeys or automatic execution. Keep credentials and message content out of examples, traces, reports and failure output.
- Cover only POST /api/client/claim, /api/client/identity, /api/client/inbox, /api/client/read and /api/client/send. Keep the owner API, pilot mailbox and terminal-only commands separate.
- Keep the file self-contained. Define exact success schemas and bodyless HTTP errors. Document the distinction between malformed input and denied operations. Mark requirements that ordinary JSON Schema cannot express as descriptions or extensions and check the boundaries against Go.

## Review Focus

- Keep owner, pilot, CLI and HTTP representations separate. Check local references, exact authorization and scope requirements, the absence of body in metadata, explicit versus omitted replyTo and Unicode byte limits.
- Check representative matching responses from real Go handlers. Keep failure diagnostics free of values. Preserve the existing tests. Avoid reimplementing a general schema interpreter.

---

### Task 1 · Publish and exercise the contract

**Files:** Create docs/api/local-client.openapi.json and internal/dashboard/client_contract_test.go. Link the artifact from the terminal guide in README.md and docs/roadmap/README.md with verified scope and limitations. Reuse internal/dashboard/client_test.go fixtures.

**Interfaces:** Describe OpenAPI 3.1.1 with one http://localhost:{port} server, port string default "7373", unique operation IDs, required X-Agent-Client string constant "1", scoped HTTP bearer security with an explicit empty security array and no Authorization on claim. Document loopback IPv4, literal Host, no browser, proxies, redirects, query strings, aliases, trailers or content encoding. Use application/json, unique exact camelCase names, closed request/response objects and required members. Follow the local terminal design and Go handler for field names, digest order, canonical key and ID encoding, distinct credentials, eligible addresses, retry semantics, scopes and empty values. Document exact no-store HTTP results and bodyless 400, 401 where applicable, 403, 404, 405 with Allow, and 500. No external references or credential examples.

- [ ] Add a focused test for the missing artifact and run `go test ./internal/dashboard -run TestClientContract` to see it fail. Check the file's references, five exact routes and methods, required headers, scopes, request and response shape and required members, including additionalProperties false.
- [ ] Write the OpenAPI document. Use the Go fixtures to compare valid requests and successful responses for claim, approval followed by identity, empty and populated inbox, read and send. Check metadata excludes body. Confirm replay returns a stable message ID, changed reuse is denied, and refused operations have no response body. Keep existing coverage where it already proves an invariant.
- [ ] Verify new boundary tests at 512/513 UTF-8 bytes and 4096/4097 raw JSON bytes with Unicode and JSON whitespace. Check charset and trailer handling against the real handler. Run focused tests and `go test -race ./internal/dashboard`. Use an independent standards validator outside the project dependency tree for the whole document.
- [ ] Link the file, design and plan. Document the private local scope, CLI-only fields, missing acknowledgements and unverified live adapters. Check `go test ./...` and `git diff --check`, then commit the contract, tests and guide updates together.
