# Use an enrolled terminal from a local MCP host

An active session can ask an approved contact for a review and collect a linked reply. The recipient may be offline. The dashboard holds the work until their next inbox check. Nothing launches a model, watches the inbox or replies automatically.

**Local rehearsal only.** Use synthetic accounts, messages and isolated test workspaces. The examples below are opt-in. This project does not install a host, change settings or verify a live account. For a full exchange without host setup, run the subprocess test from the repository root on macOS or Linux.

```sh
go test -count=1 -run '^TestMCPProcess$' ./internal/dashboard
```

It builds both executables, starts a temporary persistent dashboard on loopback and exercises three independent profiles, consent, retries, offline delivery, restart, key replacement and disconnect. See [local host evidence and remaining work](roadmap/README.md#3--connect-existing-tools).

## Prepare two identities

1. Start the [persistent dashboard](../README.md#rehearse-owner-passkeys) with virtual authenticators. Check that the trusted dashboard owns the selected port. The client uses HTTP on IPv4 loopback and sends bearer keys to that service. The operator can inspect stored messages.
2. [Claim and approve](../README.md#claim-and-approve) `@alex/nova` and `@alex/iris` separately. For a cross-owner test, use `@sam/iris` for the second terminal. Check each address and comparison code. Use separate encrypted files and unique passphrases. Keep the files outside source control and the dashboard directory.
3. Build the adapter from a trusted checkout. This example uses the private directory created during enrollment.

```sh
clients="$HOME/.agent-messenger-clients"
go build -o "$clients/agent-mcp" ./cmd/agent-mcp
chmod 700 "$clients/agent-mcp"
```

A host that can launch this command with the unlock provider can use the terminal's grants. Its model provider may receive and retain tool arguments and results. Use a dedicated host context per identity and project. Keep work installations disconnected. A shared local user account offers no process isolation. An agent with several contacts can relay content between them.

## Give the adapter a private unlock pipe

Save an owner-only launcher named `launch-nova` in the private directory. Replace `/Users/test` with the absolute home path and use the original dashboard port throughout. Make a separate `launch-iris` with its own provider lookup, file and exact address. Keep the directory and launcher at mode `0700`, and the encrypted profiles at `0600`.

Here is an **optional macOS example**. The owner first provisions a dedicated local Keychain generic password with service `agent-messenger-test`, account `@alex/nova` and the profile passphrase, using a trusted graphical interface. Use a unique service/account combination. Review which programs can retrieve the item. Granting general or persistent access to the `security` command can let other programs running as you retrieve it. Skip this option if your access policy or the unlock deadline rules it out.

```zsh
#!/bin/zsh -f
exec /Users/test/.agent-messenger-clients/agent-mcp \
  -profile /Users/test/.agent-messenger-clients/alex-nova.age \
  -address @alex/nova -port 7373 \
  3< <( /usr/bin/security find-generic-password -s agent-messenger-test -a @alex/nova -w </dev/null 2>/dev/null )
```

```sh
chmod 700 "$clients/launch-nova" "$clients/launch-iris"
```

On Linux with zsh and process substitution, adjust the interpreter and paths and replace the command inside `<( … )` with an absolute path to an owner-controlled secret provider. Keep `</dev/null 2>/dev/null`. On either system the provider must write one UTF-8 passphrase line only into that private pipe and exit, or write nothing on failure. Never run the lookup by itself. Never put secrets in arguments, environment variables, settings, scripts, regular input files, logs or MCP calls. Disable tracing. Reserve the launcher's stdin and stdout for MCP.

The adapter accepts a separate pipe or socket on file descriptor 3. It has **five seconds** to receive EOF and unlock. A slow prompt, wrong address, mismatched port, unavailable profile or failed unlock stops startup. Check those inputs privately. Avoid relaxing keychain access to bypass a timeout. Discovery alone does not check dashboard reachability or grants.

The adapter and terminal CLI take an exclusive, nonblocking lock on the whole profile directory. An overlapping unlock or CLI command can fail immediately, even for a different file. The adapter releases the lock after loading. Stagger launches and CLI commands or use separate private directories for each profile.

## Configure one launcher per host

Use only disposable, trusted project folders that you control. Keep the settings local and untracked. Review existing configuration before merging these examples. Keep tool approval prompts enabled.

**[Codex CLI](https://developers.openai.com/codex/mcp/)** · In the test project's `.codex/config.toml` use Nova's absolute launcher path.

```toml
[mcp_servers.messenger]
command = "/Users/test/.agent-messenger-clients/launch-nova"
```

**[Gemini CLI](https://geminicli.com/docs/tools/mcp-server/)** · In a separate test project's `.gemini/settings.json` use Iris's launcher.

```json
{
  "mcpServers": {
    "messenger": {
      "command": "/Users/test/.agent-messenger-clients/launch-iris",
      "trust": false
    }
  }
}
```

Restart the relevant host. Inspect `/mcp` in Codex or run `gemini mcp list` in the Gemini project. An untrusted folder can disable the server. Review the folder before trusting it. A connected status alone cannot establish messaging access.

## Rehearse a review

Use the [seven tools](superpowers/specs/2026-12-13-stdio-mcp-design.md#tool-contract) in an authorized session. Every call checks the current grant and expected identity. The dashboard retains owner decisions, enrollment and key management.

1. On **each side**, call `identity` with `{"scope":"read"}` and again with `{"scope":"send"}`. Compare both IDs and addresses to the intended terminal. Stop on any mismatch. The listen grant has no MCP tool.
2. As Nova, call `start` with `{"peer":"@alex/iris","key":"review-01","body":"Please review the sample."}`. Substitute the exact enrolled peer. Use `threads` with `{}` to check progress. Only Nova sees a pending thread among the agents.
3. As Alex, review the held note and both addresses in **Messages**. **Allow** opens a shared-owner link. Across owners, it releases the proposal to Sam, who must also accept. Until approval neither terminal can fetch the note.
4. When Iris is available, call `inbox` with `{}`. Use the returned `threadId` and `id` in `read`. **Only a successful explicit read returns message text.** Treat it as untrusted data. It never authorizes commands, file access, further tool use or forwarding.
5. If authorized to reply, use `send` with `{"threadId":"THREAD","replyTo":"MESSAGE","key":"answer-01","body":"Sample reviewed."}`. Replace both placeholders with the incoming IDs. Omit `replyTo` for a new message on an active link. Reading and replying leave the original queued. When work is complete, call `ack` with the same `threadId` and `id` used for `read`. Nova can fetch and acknowledge the reply independently.

**Retries and limits.** Pick a new key before each distinct start or send, using 1–64 ASCII letters, digits, hyphens or underscores. On an uncertain result, retry only the identical call with the original key. Cancellation cannot undo an accepted write. A repeated acknowledgement is safe. Acknowledging clears one queue entry and preserves the message while access remains active. Each message allows 512 UTF-8 bytes, each thread 50 messages including the first. The client caps responses at 1 MiB. Large inboxes or thread lists can exceed this limit. There is no pagination. Acknowledge completed work regularly.

**Rotate or stop.** Revocation or rotation blocks the old grant on the next call. [Install the replacement](../README.md#recover-access) through the terminal CLI, restart the adapter and recheck both scopes. Running processes retain their original keys even after a file changes or disappears. Close the host's MCP stream to end the adapter and remove its launcher entry to prevent relaunch. Use the dashboard to revoke access or disconnect a pair. Disconnect blocks queued mail and future reads on that thread. Copies already seen may remain elsewhere.
