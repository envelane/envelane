#!/usr/bin/env bash
set -euo pipefail

: "${ENVELANE_API_KEY:?Set a workspace API key}"
: "${DOMAIN_ID:?Set the ID of a verified agent_custom domain}"
: "${TO:?Set a recipient address you control}"
command -v envelane >/dev/null || { echo "Install the Envelane CLI first" >&2; exit 1; }

api=https://api.envelane.dev
headers=(-H "Authorization: Bearer $ENVELANE_API_KEY" -H 'Content-Type: application/json')

# Keep the one-time password out of terminal output.
inbox_id=$(
  node -e 'console.log(JSON.stringify({
    domain_id: process.env.DOMAIN_ID, local_part: "triage", inbox_type: "agent",
    send_policy: {mode: "rate_limited", max_per_minute: 5,
      max_recipients_per_day: 50, require_human_approval_new_domains: true}
  }))' |
    curl -qfsS "${headers[@]}" --data-binary @- "$api/v1/inboxes" |
    node -e 'const {id} = JSON.parse(require("node:fs").readFileSync(0, "utf8"));
      if (!id) throw Error("Missing inbox ID");
      console.log(id)'
)
echo "Created inbox $inbox_id"

response=$(
  node -e 'console.log(JSON.stringify({
    to: [process.env.TO], subject: "Agent quickstart", body_text: "Hello from triage."
  }))' |
    curl -qsS "${headers[@]}" -H "Idempotency-Key: quickstart-$inbox_id" \
      --data-binary @- -w '\n%{http_code}' "$api/v1/inboxes/$inbox_id/messages"
)
status=${response##*$'\n'}
if [[ "$status" != 202 ]]; then
  echo "Send failed (HTTP $status) for inbox $inbox_id" >&2
  exit 1
fi

state=$(node -e 'console.log(JSON.parse(require("node:fs").readFileSync(0, "utf8")).status)' \
  <<<"${response%$'\n'*}")
case "$state" in
  queued) echo "Queued for delivery. Watch for delivery events." ;;
  pending_human_approval) echo "Review the message in Dashboard → Approvals." ;;
  held) echo "Held for operator review. Do not resend." ;;
  *) echo "Unexpected send status (HTTP 202)" >&2; exit 1 ;;
esac

echo "Watching new events. Press Ctrl-C to stop."
envelane --api-url "$api" events tail "$inbox_id" --json
