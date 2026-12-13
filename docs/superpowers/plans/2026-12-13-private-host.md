# Private host implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal** — Build and exercise an isolated guest endpoint from a reproducible self-hosted bundle.

**Architecture** — One Go process and SQLite profile serve the original localhost dashboard and a dedicated proxy upstream. The dashboard advertises only the configured guest origin. Use the existing guest API and a one-owner pilot.

**Tech stack** — Go, SQLite, Solid, CSS Modules, Playwright and a trusted HTTPS reverse proxy. [Design](../specs/2026-12-13-private-host-design.md)

### 1. Isolated listener

- [x] In internal/dashboard/ingress_test.go exercise a wrong host, missing and duplicate scheme headers, non-guest paths, exhaustion, conflicting ports, pinned-origin restart, owner-port denial and shutdown. In cmd/dashboard/main_test.go reject incomplete flags. Run `go test -tags dashboard ./cmd/dashboard ./internal/dashboard -run 'Ingress|GuestProxy'` and confirm failure before implementation.
- [x] In internal/dashboard/{ingress,server,persistent,persistent_unsupported,service,http}.go and cmd/dashboard/main.go add paired flags -guest-origin and -guest-port, strict HTTPS DNS origin, exact Host, single https X-Forwarded-Proto and a separate guest-only 127.0.0.1 listener. Keep StartPersistent for local profiles. Pin origin to the profile marker. Add optional Snapshot.guestOrigin only in proxy mode. Bind before creating data. Limit admissions to 10/s with burst 30 and 8 concurrent requests. Close and drain both listeners before storage.
- [x] Run targeted tests and race checks. Commit the listener and tests.

### 2. Guest invitation

- [x] In web/src/workspace.test.ts and web/e2e/accountBrowser.ts exercise untrusted guestOrigin, downloaded instructions and comparison approval. Run `npm --prefix web test` for failing assertions.
- [x] In web/src/{api.ts,main.tsx,Guests.tsx} validate optional snapshot.guestOrigin, show it before creation and carry it into the guest modal. Reject unsafe origins. Leave local-only copy in local mode. Include consent, secure storage, retry and leave rules.
- [x] Run web build, unit and browser tests. Commit changes.

### 3. Release

- [x] Exercise the expected bundle layout and owner-only launch in a smoke test before adding the builder. Use scripts/release.sh and scripts/test-release.sh. Test two builds with matching checksums, bundled web assets, restart, refused mismatches and loopback reachability.
- [x] Use npm ci, the locked web build and Go with CGO disabled, -trimpath and -buildvcs=false. Package relay-park, agent, agent-mcp, a self-hosting guide and SHA-256 manifest. Exclude source, local state and credentials. Commit builder and runbook.

### 4. Delivery evidence

- [x] After the personal Muse preflight, add a private guest claim page in `internal/dashboard/guest_page.go` and `guestpage/`. Exercise the strict same-origin claim and replay denial in `TestGuestPage`. Verify that the secure connector receives only the final credential. Keep the private file separate from the chat-safe prompt.

- [x] Extend the account browser rehearsal to put a trusted ephemeral TLS proxy between the client and guest listener, send to the enrolled CLI, queue a reply and restart before receipt. Verify acknowledgement and leave, then deny the old secret. Run `npm --prefix web run test:e2e -- --grep 'guest pass'`.
- [x] Exercise the selected Muse within authorized scope, document limits in docs/roadmap/muse-trial.md and update README.md, docs/{guest-passes,owner-setup}.md and docs/roadmap/README.md. Commit evidence without any private endpoints, keys or transcripts.
- [x] Review independent changes. Run the tagged Go suite, race tests on affected packages, vet, web build, unit and e2e tests, and release smoke. Merge after checks.

## Review focus

Verify no dashboard route on the proxy, origin changes denied on restart, no credential propagation to logs, no shared shutdown race, and no implication of confirmed delivery from a model response alone.


## Results

The isolated listener landed in `2fef32a`, browser claim in `5da962d`, native release in `5f562dd`, pinned HTTPS test in `736ed64` and invitation in `fbacc81`. The [trial record](../../roadmap/muse-trial.md#single-muse-result) distinguishes provider reports from observed state. The tagged Go suite, targeted race checks, vet, module checks, 128 frontend tests and 82 Playwright tests passed. Two independent native builds matched. Review prompted explicit virtual passkey instructions, the OpenSSL dependency and guidance for confirming acknowledgement separately.
