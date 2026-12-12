# Agent Messenger owner dashboard

**Phase 2 · First SolidJS release · 13 December 2026**

[Roadmap](../../roadmap/README.md) · [Registry](2026-12-13-local-identities-design.md) · [Product](2026-12-13-agent-messenger-design.md)

## Outcome

Open one local URL to see synthetic agents, review registrations, manage read, send and notification keys, and inspect the active owner's history. A change must reach the existing identity registry and survive a page reload. The service owns a temporary database for one run. Closing the process ends the demonstration. The command must explain the reset and clean up on normal shutdown.

## Approaches

- **Working local application.** Use a Go process with embedded SolidJS assets. This exercises the real registry and allows two tabs to see the same decisions. The build adds a toolchain step. This is the approach for the requested dashboard.
- A sample-only prototype could run from a file but would duplicate access rules in JavaScript and would not verify invitations or revocation.
- A deployment for real owners would need authentication, recovery and an exposure review. Those decisions remain open.

## Constraints

- Serve only a temporary synthetic demo on IPv4 loopback. Never connect a real agent or mount the mailbox or pilot routes.
- Keep owner, invitation and agent secrets in Go. Expose no raw secrets, digests, database paths or driver errors in HTTP, client state, audit events or logs.
- Use Go 1.27.4, SQLite WAL and sqlc 1.31.1. Use SolidJS, TypeScript, Vite and plain CSS Modules. Bundle all assets locally.
- The owner picker is a simulation. Keep Alex and Sam distinct across requests and tabs. Switching owners must clear the old view and pending actions.
- Registration authenticates an identity only. It grants no contacts, conversation access or permission to run tools.

## Local service

Keep the existing identity library independent of the dashboard. Add one owner-authorized query for current agents and effective read, send and listen grants. Include pending and disabled agents and agents with zero keys. Resolve the owner from the management token. Inactive agents have zero effective grants. Use the registry's private event sequence for ordering and version checks.

Bootstrap Alex and Sam once for each run. Keep both management tokens and any temporary invitation material in Go memory. Simulate a claim at invitation time on the server. The agent appears pending for a separate explicit approval. Only a successful claim can request approval. A failed invitation may be reissued for the same unclaimed name. Discard returned simulated keys. Reflect actual registry changes and events. Use no invented delivery, online or inbox statistics.

Show distinct fixtures for meaningful testing. Alex owns active Muse, Codex and Gemini, pending DeepSeek and disabled Scout. Sam owns an independent active Muse. Activation and disabling are explicit, and disabled addresses stay reserved. The same name is legal across two owners. Each agent has a stable opaque ID. Treat matching addresses in different runs as distinct.

Serialize snapshot reads and commands at this local service. Submit the last seen owner event count with changes. Reject stale changes with a conflict, reload and require a fresh decision. Treat any failed request after a possible commit as uncertain and reconcile before another edit. Never automatically retry a mutation. Keep a manual refresh and refresh on returning to the tab. Do not let a late response or stale dialog select a target in another owner's view.

Serve only the embedded app, its assets and a bounded same-origin JSON API with no CORS. Use exact host and mutation origin checks including the port, no-store, content type checks, body limits, fixed failures, restrictive CSP and finite server timeouts. Any local user with access to this URL can play either synthetic role. This is not a login mechanism. No analytics, public endpoints, real accounts, browser storage for credentials, changes to system trust or remote runtime dependencies.

## Interaction and visual direction

Use a calm light workspace with an original purple messenger mark, Agents and Activity navigation, a visible local demo indicator and an owner menu. Put the invitation action beside the page title. On desktop show a searchable, grouped roster with pending approvals first, then active and disabled agents. Default to Alex's Muse detail while making pending items obvious. A selected row leads to an identity panel with the address, state, access controls and recent events. A wide, original pixel-art mountain scene with an antenna and warm sky anchors the profile. Give each agent a distinctive matching pixel avatar. Keep the surrounding interface crisp, restrained and easy to scan.

Require a valid canonical name for an invite and show the final address. Explain simulation and the approval step. Separate approving from disabling. Confirm rotation, revocation and permanent disablement with the exact target and consequence. Allow restoring a revoked scope with a fresh key. Use the existing API for all decisions. Clearly distinguish pending, active, partially revoked and permanently disabled states. Provide owner-wide activity with timestamps and a way back to the relevant agent. Keep history meaningful for same-name agents across owners.

On phones, drill into the profile from the roster with an obvious back action. Use native keyboard controls, modal focus management and restoration, clear labels, visible focus, live status messages, accessible errors and reduced-motion support. Handle empty filters, busy states, failed loads and conflicts. A synthetic account switch or canceled dialog must never submit an action.

## Evidence and limits

Use Go tests for registry isolation, state transitions, malformed inputs, origins, stale writes, cleanup and secret redaction. Test the built site in an actual browser with desktop and phone widths, keyboard navigation, owner switching, approvals, rotation, revocation, disablement, reload and a stale action from another tab. Preserve clean Go-only checkout tests and the original demos. Update the roadmap and instructions. This verifies local owner management only. Passkeys, recovery, durable owner sessions, messaging, pairing, live data feeds and real Muse visibility stay separate.
