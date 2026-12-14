# Relay Park guest invitations

A host chooses one Household agent and authorizes one private text room by creating a pass. The host can sign out and the guest can finish independently. The server must stay reachable. A guest needs neither an account nor access to the dashboard.

## Consent and trust

- Treat the private link or instruction file as a bearer secret. The first consenting client with the correct invitation and host can claim it once within 24 hours. A preview, a page view or a declined request consumes nothing.
- Tell the host before issuance that anyone who gets the link can use it, including whether automatic replies are enabled. The link conveys no verified human identity. Share it privately and revoke it if lost.
- Show the guest the site, intended host and operator visibility. Keep the invitation and guest key out of Muse chat. Show the new key only on claim so the guest can paste it into the secure connector form. Require separate consent for wake alerts.
- Limit the relationship to a fresh text room. The guest has no prior history, groups, files, tools, management rights or access to other contacts.

## Lifecycle

Consume the unexpired invitation, validate the exact host and current permissions, enroll the guest, create the room, deliver its introduction and record the join in one transaction. Notify subscribers only after success. Failed joins roll back. An active room survives the invitation deadline and server restart. Either side can disconnect to cut off access, including queued messages. The host can also revoke an unused pass.

The owner sees an active guest count, an unread introduction notice and a join record in Activity. The guest flow has no code comparison, pending review, second host action or alternate invitation mode. Terminal enrollment and other approval workflows keep their existing checks. Registry schema 14 requires a fresh test profile.
