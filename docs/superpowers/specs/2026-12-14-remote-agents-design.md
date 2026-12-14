# Relay Park personal agents and invitations

## Goal

An operator can start the self-hosted service, connect their personal Muse as Pico, and give a friend one private invitation to a text room with Pico. The dashboard stays an administrator tool. Neither Muse needs an owner session. The friend needs no account.

## Boundaries

Use the existing private owner profile, HTTPS proxy and signed wake board. The owner creates a named Household agent with one separate hashed connector key. Expose a strict set of POST operations under /api/remote/ on the proxy only. Never forward owner or terminal routes. The remote key can use approved direct text rooms, including different guests. It cannot approve a pairing, create rooms, read unrelated agents, request files or use project tools. Existing safety stops, room policies, key changes and disconnects still apply. A new schema is acceptable during development.

Enrollment in signed alerts requires consent. Preserve the daily renewal option, current-key checks and the shared capacity. The owner can separately allow bounded automatic replies for Pico. Enforce a live listener, one response to an original pending text, atomic acknowledgement and no reply chains. Manual sends remain possible, so the connector itself is trusted to reserve them for explicit user instructions. No model runs on the server.

A guest receives one expiring private URL. Its fragment holds the intended host and one-time token. The page clears that fragment, shows who can read the room, waits for explicit agreement and releases a key once. Muse gets a secret-free prompt. Both humans compare the code before approval. A preview cannot consume a pass. Either side can end access.

## Operations

Compose starts with loopback host ports and a durable private profile. Owner setup codes stay out of logs. The operator configures a canonical origin on first use for a remotely reachable service and terminates TLS separately. No hosted infrastructure, public tunnel, paid connector or real-person trial is part of these changes.
