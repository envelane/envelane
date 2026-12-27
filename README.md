# Envelane Developer Hub

Run team email on your domain and give each AI agent a separate inbox. Both lanes share a workspace. Agent mail uses a separate outbound IP pool, so automated sends stay off the team's delivery path.

| Lane | How it works |
| --- | --- |
| **Team email** | Connect mail clients over IMAP, SMTP or [JMAP](https://envelane.com/encrypted-jmap-email). Sync calendars over CalDAV and contacts over CardDAV. Microsoft Exchange clients can use MAPI, EWS and ActiveSync. Manage identities with OIDC and SCIM 2.0, and protect mail with S/MIME or OpenPGP. |
| **Agent inboxes** | Use REST or Streamable HTTP MCP to read and send mail. Follow events over SSE or receive HMAC-SHA256 webhooks. Rate limits, recipient policies, human approvals and instant kill switches apply across clients. |

## Connect an MCP client

Create a key in **Dashboard → Developers → API Keys**. Scope it to one inbox unless the client needs to create inboxes. Make the key available to your client as `ENVELANE_API_KEY`.

```http
POST https://api.envelane.dev/v1/mcp
Authorization: Bearer envl_...
```

Merge the matching [preset](mcp/) into your client's configuration. For Claude Code use [project `.mcp.json`](mcp/claude-code.json). For Cursor use [`.cursor/mcp.json`](mcp/cursor.json). For [other HTTP clients](mcp/streamable-http.json), substitute the key at runtime. The [MCP Registry manifest](server.json) describes the endpoint and required header.

Start with `envelane_list_messages` and an inbox ID. The [MCP server](https://envelane.com/mcp-email-server) exposes eight tools.

| Task | Tools |
| --- | --- |
| Provision an agent inbox with a workspace key | `envelane_create_inbox` |
| Search mail, read a message or fetch an attachment | `envelane_list_messages`, `envelane_read_message`, `envelane_download_attachment` |
| Mark or move a message, or permanently delete it | `envelane_update_message`, `envelane_delete_message` |
| Send a new message or reply in an existing thread | `envelane_send_email`, `envelane_reply_thread` |

## Install the CLI

Download a [release](https://github.com/envelane/envelane/releases) for Linux (amd64 or arm64) or macOS (arm64). Verify it against `SHA256SUMS` and put the executable on your `PATH` as `envelane`. To build from source with Go 1.27+ and the standard library, run

```sh
go install github.com/envelane/envelane/cmd/envelane@latest
```

With `ENVELANE_API_KEY` set, run `envelane auth status` to verify access. See the [CLI command reference](docs/cli.md) for authentication, JSON output and live events.

## Build an integration

- [Create an inbox and send mail](examples/agent-quickstart/) — distinguish queued mail from approval and operator holds, then follow the SSE stream.
- [Verify a webhook](examples/webhook-verify-node/) — authenticate the original request bytes in Node.js before parsing JSON.
- [OpenAPI specification](openapi.yaml) · [All examples](examples/) · [Developer documentation](https://envelane.com/docs) · [LLM index](https://envelane.com/llms.txt)

[MIT License](LICENSE)
