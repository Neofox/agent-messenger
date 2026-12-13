# Automatic expiration implementation plan

Use Superpowers subagent-driven development and independent reviews. Follow the [retention design](../specs/2026-12-13-retention-design.md) with synthetic identities only. Use failing tests before changes, commit each area separately, then run integration checks.

## Contract

- Persistent owner snapshots add `retention: {messages:"30d",files:"7d"}`. Both values independently allow `1d`, `7d`, `30d`, `90d`, `forever`. Persistent owner action `{kind:"setRetention",version,retention:{messages,files}}` has no other fields. One action sets both periods. No demo or client policy.
- Registry exposes `type Retention struct { Messages string; Files string }` with lowercase JSON names, `Retention.Valid() bool`, `Registry.Retention(ctx,ownerToken) (Retention,error)`, `Registry.SetRetention(ctx,ownerToken string,policy Retention) error`, `Registry.Expire(ctx) error`. Append owner-wide events `retention_changed` and `content_expired` with no subject, scope or contents. Changes expire old content under both old and new limits. Avoid disclosing proposals or effects to an uninvolved owner.
- Registry owner thread and group message structs return Body empty, Attachment empty and ReplyTo empty on expired posts. Dashboard owner messages then include `expired:true` and otherwise omit that flag. The other fields, including ID and time, remain. Agent operations never expose the placeholder. File-only expiry retains the existing removed marker. Keep the client wire shapes.
- Use existing dashboard action locking and stale version handling. Ensure sweeps run before version checks and snapshots, and expose current audit versions. Stop idle cleanup before SQLite closes.

## 1. Storage and enforcement
- [ ] Write identity tests with a controlled clock for deadlines, settings, stale retries, memberships, closed and held content, file-only deletion, counts, restart, atomicity and owner isolation.
- [ ] Implement registry and queries under internal/identity, including schema 8 and startup. Regenerate SQL with sqlc and verify identity tests, vet and race.

## 2. Dashboard service
- [ ] Test versioned policy actions, exact inputs, demo rejection, expiry, restart, old profile refusal and shutdown.
- [ ] Implement persistent lifecycle, message projections, server expiration and version checks in internal/dashboard.

## 3. Administration
- [ ] Add failing unit and browser tests for settings, confirmation, expiry, stale decisions and keyboard use.
- [ ] Implement persistent-only Activity settings, expired messages, event display and refresh in web with Solid and CSS Modules. Check small screens, focus and accessibility.

## 4. Guidance and verification
- [ ] Update the README, agent and MCP guidance, roadmap and handbook. Explain cross-owner effects, timer origins, caps, remaining metadata and copies.
- [ ] Independently review each area. Verify local synthetic owner settings and automatic expiry with actual clients, prior directory refusal, all Go checks, frontend tests, build and Chromium. Merge to local main and retest.
