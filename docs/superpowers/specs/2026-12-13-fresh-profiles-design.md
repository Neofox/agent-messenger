# Fresh owner profiles

The project has no released storage format. Install one schema for new profiles and reopen only that exact format. Reject older profiles without migrating, seeding or overwriting them. Check the marker before binding sessions. Keep integrity checks and private file handling.

## Constraints

- Persistent profiles contain the synthetic Alex and Sam accounts, initially with no agents. Pin both owners by immutable ID and handle. Never create or rotate runtime Muse grants. Use schema version 4 and a new profile marker. Requiring a fresh directory is acceptable. Never reset an existing directory automatically.
- Accept any valid terminal name, including muse, codex, gemini, deepseek and scout, under either owner. Enforce the same project, credential and pair authorization for all. No implicit Household fallback. Only terminal-to-terminal contact is valid in persistent profiles.
- Persistent owner snapshots contain a required clients list and no simulated thread. The separate disposable demo keeps its simulated thread and no clients. Browser owners administer persistent conversations. Clients alone initiate or send. Existing CLI, MCP, hook and client HTTP operations retain their shapes.
- Preserve local synthetic-only operation. Test meaningful replacements for migrated scenarios including passkeys, fresh empty views, private contact, restart, recovery, independent acknowledgements, stale decisions, closed links and corruption rejection.

## Boundaries

Keep the independent disposable simulator and HTTPS rehearsal. They explicitly exercise current behavior. Remove compatibility special cases for superseded dashboard profiles, identities, mixed contacts and addresses. Keep the normal browser API support and SDK response privacy protections. Historical design records remain dated context. Current guides describe only the supported setup.
