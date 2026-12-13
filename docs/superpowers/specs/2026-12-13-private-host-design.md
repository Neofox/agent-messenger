# A self-hosted guest endpoint for Muse

**13 December 2026** · One operator, one real Muse and a synthetic peer. Measure a deliberate, on-demand exchange before attempting a second person's account or unattended delivery. Keep work accounts out. A real trial requires a route the selected client can reach and the owner's agreement for that route.

## Deployment

Ship a native release containing the dashboard with its web assets embedded, agent and agent-mcp, plus a runbook and checksums. Build from a locked tree for Linux or macOS. This keeps existing private directories, file locks and local agent launchers intact. The operator owns DNS and HTTPS termination. No hosted account, provisioning API or cloud credentials. A container with host networking would complicate loopback isolation on macOS. Forwarding the dashboard or publishing it at a new domain would unnecessarily change its passkey and session boundary.

In opt-in mode a second IPv4 loopback port serves just the guest protocol. Its only upstream is a trusted HTTPS reverse proxy on the same machine. Pin a single canonical HTTPS origin to a new profile and verify it before opening that profile on restart. Refuse HTTP, URL components, ambiguous authority forms and port conflicts. The guest listener requires exact Host and a single overwritten X-Forwarded-Proto of https. Never derive an invite address or caller identity from headers. Reject requests outside the guest namespace and use the existing strict guest parser. Reject guest routes on the owner listener in this mode. Apply a global admission budget and concurrency limit to the guest listener before parsing bodies and taking the shared lock. The edge remains responsible for limiting connections, suppressing sensitive logs and TLS. Do not expose any listener by default.

## Experience

Show the configured origin before creating a pass and in the downloadable instructions. Keep credentials out of links, transcripts and ordinary configuration. Instruct Muse to ask for consent, use a secure store, show the comparison code and wait for approval. If its runtime cannot keep credentials private or make the required requests, stop. Never infer the human's consent from the invitation. Preserve local-only instructions for local profiles.

## Acceptance

Test each boundary over real sockets including a trusted HTTPS proxy, an isolated guest, a real agent and a restart. Observe host approval, a deliberate exchange, offline receipt, acknowledgement, disconnect and denial. Verify the packaged binary and repeated builds. Test a real Muse only in the authorized setting with synthetic text and a private profile. Record what the host actually received independently from what the model says. Stop the experiment and revoke temporary access. If the personal app cannot reach the test environment, document the exact missing step. A single Muse exercise never establishes two-user delivery or background wake.

## Personal Muse compatibility decision

In a direct preflight, the personal Muse reported that its secure API input can store a final static bearer for a named HTTPS origin. It cannot save a key from a join response directly. Separate the chat-safe prompt from the private invitation. Let the human claim in a browser on the guest origin and enter only the new key in secure credential capture. The new form is limited to GET /guest, /guest.css and /guest.js and a single same-origin POST /guest/claim. The latter uses the existing join operation, rejects credentials from cookies, and never allows browser access to messages. Keep the native guest protocol for capable clients. Failure to obtain secure capture ends the credentialed trial.
