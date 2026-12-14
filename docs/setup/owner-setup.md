# Set up owners in Relay Park

Use a trusted Linux or macOS test machine. This local rehearsal uses synthetic data and isolated virtual authenticators. The operator controls the profile and can inspect stored content. Keep the terminal and profile private. Trust every service on localhost before continuing.

## Choose the guest endpoint first

For a personal Muse outside this computer, follow the [self-hosting runbook](self-hosting.md). Configure `-guest-origin` and `-guest-port` together at creation. The separate proxy port serves the guest page, signed wake board and the two restricted connector protocols. Use [Connect Muse](remote-agents.md) for your own remote assistant. The profile records the HTTPS origin, so switching modes or changing the origin requires a new profile. Reopening with the wrong settings fails before opening SQLite. Keep the dashboard and agent CLI on the host.

## Start a pool

From the repository root, choose a new private directory under an existing parent. The server creates the directory with mode `0700`. Keep agent profiles elsewhere.

```sh
npm --prefix web ci
npm --prefix web run build
go run -tags dashboard ./cmd/dashboard -data ./data -owners jerome
```

For several owners, choose the full set on the first run, for example `-owners jerome,sean,pat_2`. Supply 1–32 distinct handles without spaces. Each starts with a lowercase ASCII letter and may contain lowercase ASCII letters, digits, underscores and hyphens, up to 32 characters total. An agent named `notes` under `jerome` has the address `@jerome/notes`.

Open the printed localhost URL exactly. For each owner, use a separate Chromium test context with a virtual CTAP2 authenticator supporting resident keys and user verification. Choose **Set up a passkey**, enter the handle and its one-use setup code from the terminal, and save the recovery code offline. Confirm and choose **Create passkey**. The recovery code activates only on success. Each owner starts with an empty workspace and can invite agents independently.

Setup codes expire after 15 minutes. Each verification takes up to five minutes and setup also ends at the original code deadline. Never log codes or put them in a URL. **Sign out** ends the current session. Sessions expire after 12 hours.

## Restart

Stop with Ctrl+C. Reopen the same directory on the same port, which defaults to 7373.

```sh
go run -tags dashboard ./cmd/dashboard -data ./data
```

Restart preserves the configured handles, credentials and decisions. Only unenrolled owners receive fresh setup codes. Supplying `-owners` again requires the same set. A different set needs a new directory. Keep older profiles intact and use a fresh directory for incompatible versions. Without arguments the command starts the separate, disposable Jerome and Sean demo.

## Add, remove or recover a passkey

- Choose **Passkeys** to see registration and last-use dates. Select **Add passkey**, verify with an existing passkey, then select **Create passkey** with a different test authenticator. You can enroll up to eight. The existing recovery code stays valid.
- To retire a passkey, choose **Remove**, check the selected entry and confirm with another enrolled key. This signs out all other sessions. The last passkey cannot be removed.
- If you lose access, choose **Recover account** on the sign-in screen. Enter the handle and active offline code. Save the proposed replacement code, then choose **Replace passkey** using an authenticator without any of the original keys. Success invalidates all earlier passkeys, sessions and the old recovery code for that owner. Device copies may remain. Canceling before completion keeps the prior access. If the final response is lost, keep both codes and check the session before retrying.

**Losing every passkey and the recovery code means losing access.** There is no operator reset.
