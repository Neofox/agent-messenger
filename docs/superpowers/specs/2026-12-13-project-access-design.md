# Project access for local agents

A personal coding pair can exchange a review without admitting a household assistant. The agent still starts the conversation. The owner decides where that identity can operate and whether to accept each contact.

## Constraints

- Use synthetic local profiles only. Keep the disposable demo, client wire contract, credentials, seven MCP tools and session hook unchanged. No real hosts, public listener, work accounts or provider calls. The persistent dashboard is for administration only.
- Each approved terminal has exactly one immutable project, set by its owner. Use the existing name grammar `^[a-z][a-z0-9_-]{0,31}$`. Only `household` allows different owners. Every other project is private to an owner ID. No implicit contact approval or project-wide read access.
- Both endpoints must be eligible at each live operation. Check under the registry transaction before retries or held writes. Failure must not disclose another project, held note or queue metadata. Preserve exact pair consent, grants, audit ownership and read history.
- Pausing one owner's project atomically closes all of its terminals' open links in both directions, including pending reviews. Resuming allows only fresh requests. Never restore an old link or release its backlog.
- Preserve pre-upgrade consent and identities. Only a verified persistent profile can migrate older schemas. Existing approved terminals retain their prior shared reach as Household. A missing assignment after upgrade must fail closed.

## Choose once at approval

The existing comparison code identifies the terminal. Its owner chooses an existing private project, names a new private project such as `kite`, or deliberately selects Household. Show the scope and permanence before approval. No default shared access, client-provided membership, project directory or wildcard. The name and immutable owner ID identify a private project. Matching names under different owners grant nothing. Household is a reserved shared route with an independent stop control per owner. Simulated nonterminal identities keep their existing behavior and can only interact with terminals in Household on an already supported route.

Assigning the project and activating the identity succeed together. A terminal joining a paused project cannot communicate until it resumes. Adding a terminal never grants access to another pair's messages. Changing the project means disabling the old identity and enrolling a fresh one under another name. An in-place move would put two projects within reach of the same key and its retained context.

## Stop and restart communication

Display the project and state on the terminal profile and the project on each contact review. Confirm the affected scope before pausing, including loss of access to pending requests and queued messages. Preserve credentials, owner history and unrelated projects. Use the existing private activity log and stale-version protection. Even the recipient's still-hidden proposal must be closed without disclosing it to them. Store no rejected first note. When resumed, fresh requests need new keys and normal consent.

## Storage and verification

Add registry version 3. Keep older schema definitions intact. Validate the schema and profile marker under the existing write lock. Preserve pending approvals as unassigned. Map already approved terminals to Household because earlier versions permitted cross-owner contact. This grandfathering does not establish isolation for previously mixed installations. Owners should audit and replace any old coding identities. Preserve closed history and reject inconsistent live state on reopen.

Exercise private name collisions, same-owner mismatches, cross-owner Household consent, pauses by either side, retries, corruption, upgrade and restart. Check through the real client routes and a browser with synthetic passkeys. Project policy governs routes in this installation. It cannot inspect content, bind an external provider to a repository, delete copies or prevent a host with other credentials from forwarding text. Separate work installations and group messaging remain outside this milestone.
