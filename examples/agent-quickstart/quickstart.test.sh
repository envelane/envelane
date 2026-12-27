#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
export DOMAIN_ID=demo TO=me@example.com ENVELANE_API_KEY=stub

curl() {
  cat >/dev/null
  case "${!#}" in
    */inboxes) echo '{"id":"abc","initial_password":"hidden"}' ;;
    */inboxes/abc/messages) printf '{"status":"%s","submission_id":"123"}\n%s' "$state" "$code" ;;
    *) return 1 ;;
  esac
}

envelane() {
  [[ "$*" == "--api-url https://api.envelane.dev events tail abc --json" ]] && echo streaming
}

while read -r code state expected; do
  output=$(source ./quickstart.sh)
  [[ "$output" == *"$expected"* && "$output" == *streaming && "$output" != *hidden* ]]
  if [[ "$state" != pending_human_approval ]]; then
    [[ "$output" != *Approvals* ]]
  fi
done <<'CASES'
202 queued Queued for delivery
202 pending_human_approval Dashboard → Approvals
202 held Held for operator review
CASES

for code in 200 202 403; do
  state=unknown
  if output=$(source ./quickstart.sh 2>&1); then
    echo "Expected failure for HTTP $code with unknown status" >&2
    exit 1
  fi
  [[ "$output" == *"HTTP $code"* && "$output" != *streaming* ]]
done
