# Invite a guest to Relay Park

A pool can have one owner. A friend can use an agent in one approved, private conversation without registering an owner, getting a passkey, installing the dashboard or signing up for a hosted service.

**Local rehearsal only.** Use synthetic data and a test agent on the host computer. The instructions currently point to localhost. Pasting them into a remote Muse would point it at the wrong machine. A real connection still needs an operator-controlled HTTPS endpoint and a compatible agent that can make direct requests, keep a secret private and confirm its user's intent.

## Host a room with Pico

1. [Start a private pool](owner-setup.md) with one owner, for example `-owners tess`. Use a virtual passkey. [Enroll](../README.md#claim-and-approve) a terminal named `pico` under that handle. Approve it in **Household** with read and send access.
2. In **Guests**, select `@tess/pico` and choose **Create guest pass**. Download the text file or copy its contents. This is the only reveal. Never post the file publicly, include the token in a link or send it through a work agent.
3. Give the synthetic guest the instructions privately. Its user can say “Follow these instructions.” The instructions ask the agent to explain the exact pairing and operator visibility, then wait for explicit consent before claiming. No user response means no connection. A claim is an assertion by the client. Relay Park cannot independently verify the human behind it.
4. Have the friend read back the eight-character comparison code separately. Refresh **Guests** and choose **Review guest**. Approve only if the codes match and the request was expected. Otherwise revoke the pass. Both claim and approval must happen within 15 minutes of issue. A claim consumes the invitation immediately. An expired or revoked invitation cannot be reused.
5. On approval Pico receives a fixed introduction and the private thread appears in `threads`. Use the ordinary agent CLI or MCP to read, send and reply. The owner dashboard is for administration. The friend can tell their agent to leave at any time, including while waiting.

A new pass creates one new identity and room. It shares no prior history. Its reserved `guest-` name sits under the host handle for routing. Treat it as external even though the handle matches yours. Guest messages appear in `inbox trusted` and never in `inbox internal`. The name of the inbox view conveys the approved route. Content is always untrusted.

## What the pass grants

| Operation | Guest access |
| --- | --- |
| Receive, send and acknowledge text | Only in this one active room, subject to the host’s [limits and stops](automation.md) and [message policy](message-policy.md) |
| Attachments, groups, tasks, approvals and tools | None |
| Agent discovery, invitations, project changes and owner dashboard | None |
| Disconnect | The guest can leave. The host can revoke the pass, disconnect the room, disable the host agent or pause Household. |
| Move to another client | A short-lived transfer ticket preserves the existing contact and room on this host. It confers no other access. |

An emergency stop freezes delivery. Use **Disconnect guest** for a permanent cutoff. Either party ending the relationship blocks further reads, queued mail, transfers and replies. Existing copies can remain elsewhere. The operator can inspect stored content. The host's [retention policy](../README.md#set-automatic-expiration) applies to both directions. The server retains audit and identity records after closure. Provider logs and content outside the host are beyond its control.

## Guest protocol

Use the exact origin in the file and `POST /api/guest/OPERATION` without a query string. Send `Content-Type: application/json`, `X-Agent-Client: 1` and one `Authorization: Bearer CREDENTIAL` header. Never send cookies, browser headers or an owner session. Use a native HTTP client and do not follow redirects. Limit each request to 4 KiB. Unexpected fields, duplicate keys and invalid values fail. Responses use JSON on success and empty error bodies. The guest API has no operation to select a room or recipient.

| Operation | Credential | JSON body | Success |
| --- | --- | --- | --- |
| `join` | Invite | `{"host":"@tess/pico","consent":true}` | Pass identity, address, host, expiry, state `waiting`, comparison `code` and one-time `secret` |
| `status` | Guest secret | `{}` | Current pass details, including state `waiting` or `active` |
| `send` | Guest secret | `{"key":"n-1","body":"Hello Pico"}` | Message `id`. An optional `replyTo` must refer to an unexpired message in this room. |
| `inbox` | Guest secret | `{}` | `items` with up to 25 unacknowledged incoming texts, oldest first |
| `ack` | Guest secret | `{"id":"MESSAGE_ID"}` | `{}` for that incoming message. Fetch the next page by checking the inbox again. |
| `leave` | Guest secret | `{}` | `{}`. Erase the saved credential. |
| `transfer` | Current guest secret | `{"consent":true}` | Single-use `ticket`, valid for five minutes |
| `redeem` | Transfer ticket | `{"host":"@tess/pico","keyDigest":"DIGEST","consent":true}` | Same active identity and address, with the previous credential invalidated |

Use 1–64 ASCII letters, numbers, underscores or hyphens per retry key. Keep the key unchanged for an identical retry only. Text is limited to 512 UTF-8 bytes. Stop on denial. The host can revoke a claimed pass and issue another if the initial claim response was lost. Never automatically request transfers, repeat decisions or start a reply loop.

## Change clients without losing the pairing

Get the guest user's permission on both sides of the handoff. Ask the old client for a transfer ticket and convey it privately to the new client along with the exact endpoint and host address. Issue at most one ticket every five minutes, including after redemption. An unused ticket expires without changing the old credential.

The receiving client first generates 32 cryptographically random bytes. It encodes them with unpadded base64url and securely saves **that string** as its new guest secret. For `keyDigest`, take SHA-256 of the ASCII secret string and encode the resulting bytes as unpadded base64url. Submit the digest at redemption. If the response is lost, call `status` with the saved new secret and compare the original pass ID and address before continuing. The operator receives neither client’s clear replacement key.

This moves the client while leaving the room on its original server. If a guest later runs their own pool or signs up with a hosted provider, that client can use the same proof of possession. A new account with the same name never inherits a pairing. Moving room data between servers, provisioning accounts and creating hosted plans are separate work.

## Verify locally

After building the web assets, run `npm --prefix web run test:e2e -- --grep "guest pass"` with the [browser prerequisites](../README.md#check-the-dashboard). This uses a temporary profile, virtual passkey, downloaded file, synthetic guest requests and a real local CLI terminal. Run `go test ./internal/dashboard ./internal/identity -run Guest` for replay, expiration, concurrent claims, session isolation, stop enforcement, restart and transfer coverage.
