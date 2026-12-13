# Live inbox alerts and startup counts

## Owner intent

A connected terminal can find out when its direct or group queue changes. A returning agent can see both totals in one startup reminder. Keep the owner interface administrative. Run synthetic clients against localhost only. No third-party broker, desktop push, background model launch, work integration or changes to installed host settings.

## Two permissions

Read permits an atomic summary of unacknowledged incoming direct and group deliveries. Count every eligible delivery once, including a file note, even after withdrawal while its note remains visible. Exclude held requests, sent items, approval notices, expired posts, acknowledged deliveries and inaccessible contacts or groups. Apply membership and project rules at query time. Counts cross page boundaries. Owner review has no effect.

Listen permits an opaque queue-change signal and whether anything is pending. Keep counts, identities, projects, paths, names, timestamps and message content out of the signal. Compute a stable cursor over this recipient's exact pending set, so an acknowledgement followed by another arrival is observable even at equal totals. The cursor grants no authority. Changing read does not grant or revoke listen, and vice versa. Every wait verifies current authority, including after timeout, cancellation, disconnection, rotation or revocation. Never hold a service or database lock while waiting.

## Connected clients

Use bounded outbound waits against the existing dashboard. A waiter checks committed storage, sleeps on a change signal, rechecks on wakes and reconciles at timeout. An unrelated change must not produce an early response. This avoids an extra service, per-message tracking and unbounded connections. A restart or a transient failure cannot be treated as an empty inbox. Signals are hints about current state. Several rapid changes may coalesce.

Expose separate totals on direct user request and on opt-in startup or resume. A terminal can run a continuous count watch. An MCP adapter started with alerts enabled offers a subscribable count resource. Its update is a URI-only hint. A host must explicitly read the resource to get the current counts. No implicit list, metadata fetch, message read, acknowledgement, reply or execution. Normal tool discovery alone must not start listening. Avoid disclosing a cursor in client output or host context. Stop when denied or cancelled. Start again after key replacement. Document how to reconnect after service interruptions.

Keep the dashboard schema and profile version unchanged. Update permission wording and client guides. Distinguish observed local notifications from activation of a specific provider or model.
