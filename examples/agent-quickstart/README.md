# Send mail from an agent inbox

This creates a real `triage` inbox on a verified `agent_custom` domain and
requests one send to an address you control. Choose a domain where `triage`
is free. Sandbox domains only receive mail.

Use Bash, curl, Node.js 22+ for JSON, and the [Envelane CLI](../../docs/cli.md).
Set `ENVELANE_API_KEY` securely to a workspace key with `inboxes:write`,
`messages:send` and `messages:read`. Run from this directory.

```bash
envelane domains list  # requires domains:read, or copy the ID from the dashboard
export DOMAIN_ID='your-verified-agent-domain-id'
export TO='your-address@example.com'
./quickstart.sh
```

The script enables rate limits and human review for new recipient domains.
Accepted requests return HTTP 202. The script reads the JSON `status` field.

- `queued` means the message is waiting for delivery.
- `pending_human_approval` requires review in **Dashboard → Approvals**.
- `held` means an operator must review the message. Do not resend it.

The CLI listens for new SSE events. After delivery, reply from the recipient
mailbox to see an inbound event. Run `bash quickstart.test.sh` for an offline
check with simulated responses.

Ctrl-C stops the stream. The inbox remains in your workspace. The script
discards its one-time password. Use `envelane events tail <inbox-id> --json`
to reconnect or remove the inbox in the dashboard when finished.
