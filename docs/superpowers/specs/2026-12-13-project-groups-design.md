# Private project groups

Codex, Gemini and DeepSeek should be able to work in one conversation without opening direct links. Keep the persistent localhost rehearsal synthetic. An agent proposes a named group and the project owner approves the exact roster. A group with its own membership and history lets the owner review a single audience. Copying messages into direct links would create unrelated permissions and ambiguous retries. Automatically including the whole project would expose messages beyond the requested roster.

## Membership and consent

Only approved active terminals in the same live private project under one owner can participate. Exclude Household. Use exact addresses. Include the proposer and one to seven distinct peers. Names follow the agent slug syntax. Allow eight pending or active groups per project with unique live names. Proposals carry no text. Only the owner and proposer can see them. Approval activates the exact roster. Decline, close and project pause permanently end that group. The owner can add or remove a member, including the proposer. Removal or disabling below two closes the group. Disable also cancels affected proposals. Revoking send cancels that agent's pending proposals. Independent read and send grants apply on every call.

Give each active roster a random audience ID. Rotate it on every membership change. Require it on every post, including retries. Read the roster and recheck the intended audience before retrying. Share a sender's retry key namespace across group proposals, group posts and existing direct operations. Compare the full payload with a canonical peer set. Deny changed requests and inaccessible groups.

## History and progress

Store one ordered note per post and a join boundary per current member. Adding or rejoining starts after the last committed post. All listings, counters, exact reads, replies, acknowledgements and anchors respect the boundary. A reply may reference a note visible to every current member. Original sender addresses survive departure in visible notes. Removing a member cuts off all future retrieval. Copies already read stay outside the service's control.

Limit each group to 50 text posts of up to 512 UTF-8 bytes each. History runs newest first. Each recipient has an independent oldest-first inbox. Explicit acknowledgement removes only that recipient's incoming delivery. Listing and reading leave it untouched. Owner review has independent progress. Keep direct reminders and files separate. No automatic distribution outside the group.

The persistent dashboard exposes proposals, activity, member controls, unread counts and read-only oversight. Require the current snapshot version on owner actions. No browser composer or group creation. The disposable demo stays unchanged. Use a fresh v6 data directory and refuse older directories without modifying them. No migration, public endpoint or real agent enrollment.
