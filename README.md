# Envelane — Email for Your Team and Your AI Agents

**[envelane.com](https://envelane.com)** · **[Request Beta Invite](https://envelane.com/register?intent=agent)** · **[MCP Email Server](https://envelane.com/mcp-email-server)** · **[Developer Docs](https://envelane.com/docs)** · **[Glama Connector (TDQS Grade A)](https://glama.ai/mcp/connectors/com.envelane/email)**

Run business email on your own domain in the apps your team already uses. Give each AI agent a dedicated inbox with send limits, human approvals, and an instant kill switch. Agent mail uses its own subdomain and a physically separate outbound IP pool to keep automated sends isolated from your primary company domain.

| Mailboxes | How they work |
| --- | --- |
| **Team email** | Connect mail clients over IMAP, SMTP or [JMAP](https://envelane.com/encrypted-jmap-email), or let AI assistants read and triage selected mailboxes over Streamable HTTP MCP. Sync calendars over CalDAV and contacts over CardDAV. Microsoft Exchange clients can use MAPI, EWS and ActiveSync. Manage identities with OIDC and SCIM 2.0, and protect mail with S/MIME or OpenPGP. |
| **Agent inboxes** | Read, search and send mail over REST or Streamable HTTP MCP. Follow live events over SSE or receive signed HMAC-SHA256 webhooks. Rate limits, recipient allowlists, human approval queues and instant kill switches apply across every surface. |

## Why teams run agent email on Envelane

- **Zero-DNS sandbox.** During the private beta, invited workspaces can set up an inbound sandbox at `<workspace>.envelane.dev` in under 60 seconds. No credit card or DNS edits required. Paid plans for custom domains and outbound sending start at **$9/month**.
- **Separate outbound hosts.** Agent mail goes through `agent-mx1.envelane.dev` and team mail through `mx1.envelane.com`.
- **Inbox-scoped credentials & separation of duties:** Lock `envl_...` Bearer API keys to individual inbox IDs and least-privilege scopes (`inboxes:*`, `messages:read`, `messages:write`, `messages:send`). Keys holding `messages:send` cannot self-approve held messages.
- **Server-side send guardrails:** Enforce `inbound_only`, `allowlist_only` or `rate_limited` policies per inbox, hold first-contact external recipient domains for human review, and pause any inbox instantly (`outbound_only` or `full_lockout`).
- **EU AES-256-GCM storage:** Mailboxes and daily encrypted backups are hosted in the European Union with 1-click streaming `.mbox` `.zip` exports and zero vendor lock-in.

## Connect an MCP client

For interactive clients (Claude, ChatGPT, Codex), add `https://api.envelane.dev/v1/mcp` and sign in with **OAuth 2.1** — choose your workspace, scopes, and specific personal, shared, or agent mailboxes on the consent screen.

For headless agents and scripts, create a key in **Dashboard → Developers → API Keys**, scope it to specific inboxes unless the client needs to create inboxes, and set `ENVELANE_API_KEY`:

```http
POST https://api.envelane.dev/v1/mcp
Authorization: Bearer envl_...
```

Merge the matching [preset](mcp/) into your client's configuration. For Claude Code use [project `.mcp.json`](mcp/claude-code.json). For Cursor use [`.cursor/mcp.json`](mcp/cursor.json). For [other HTTP clients](mcp/streamable-http.json), substitute the key at runtime. You can also export ready-to-paste client snippets via `envelane mcp export --client claude|codex|http`. The [MCP Registry manifest](server.json) describes the endpoint and optional Bearer header.

Use `envelane_list_inboxes` to find visible inbox IDs or, if your key has only `messages:*` scopes, pass a known inbox ID directly to `envelane_list_messages`. The [MCP server](https://envelane.com/mcp-email-server) exposes nine tools (scored **TDQS Grade A** across all tools):

| Task | Tools | Required Scopes |
| --- | --- | --- |
| Discover visible inboxes and their IDs | `envelane_list_inboxes` | `inboxes:read` or `inboxes:write` |
| Provision a scoped agent inbox (workspace key) | `envelane_create_inbox` | `inboxes:write` |
| Search mail, read a message or fetch an attachment | `envelane_list_messages`, `envelane_read_message`, `envelane_download_attachment` | `messages:read` |
| Mark read/unread, move across folders or permanently delete | `envelane_update_message`, `envelane_delete_message` | `messages:read` + `messages:write` |
| Send a new email or reply preserving RFC 5322 thread headers | `envelane_send_email`, `envelane_reply_thread` | `messages:send` |

## Install the CLI

**Prebuilt binary (macOS & Linux, no Go required)**

```sh
curl -fsSL https://raw.githubusercontent.com/envelane/envelane/main/install.sh | sh
```

The installer verifies the [release](https://github.com/envelane/envelane/releases) against `SHA256SUMS` and installs `~/.local/bin/envelane`. Set `ENVELANE_INSTALL_DIR` to choose another directory. Run the printed `export PATH` command if prompted.

**From source with Go 1.24+**

```sh
GOBIN="$HOME/.local/bin" go install github.com/envelane/envelane/cmd/envelane@latest
export PATH="$HOME/.local/bin:$PATH"
```

Run `envelane --version` to check the installation. To keep the PATH change in new terminals, add the export line to your shell profile.

Run `envelane auth login` and compare the code in your terminal with the one in your browser. Choose a workspace and click **Authorize CLI** as an owner or admin. Use `--no-browser` to open the link on another device.

For an existing key, run `envelane auth login --with-token` for a hidden prompt or pipe in one line. In CI, set `ENVELANE_API_KEY` and run `envelane auth status` to verify access. See the [CLI command reference](docs/cli.md) for authentication, JSON output and live events.

## Build an integration

- [Create an inbox and send mail](examples/agent-quickstart/) — distinguish queued mail from approval and operator holds, then follow the SSE stream.
- [Verify a webhook](examples/webhook-verify-node/) — authenticate the original request bytes in Node.js before parsing JSON.
- [OpenAPI specification](openapi.yaml) · [All examples](examples/) · [Developer documentation](https://envelane.com/docs) · [LLM index](https://envelane.com/llms.txt)

[MIT License](LICENSE)
