#!/usr/bin/env bash
# Manages the GitHub webhooks. Personal accounts have no account-wide webhook,
# so every repository needs its own.
#
#   webhooks.sh sync        create the webhook where it is missing (new repositories)
#   webhooks.sh redeliver   resend deliveries that failed (GitHub never retries)
#   webhooks.sh test REPO   ask GitHub to resend the latest push of owner/REPO
#   webhooks.sh status      show the last delivery of every repository
#   webhooks.sh remove      delete the webhook from every repository
#
# Uses gh with the active account and GITHUB_WEBHOOK_SECRET from .env. The
# output never names a private repository.
set -euo pipefail
cd "$(dirname "$0")/.."
URL="https://hooks.fervzqz.tech/webhooks/github"

# Archived repositories are read-only and never push, so leave them out.
repos() {
  gh api --paginate 'user/repos?per_page=100&affiliation=owner' \
    --jq '.[] | select(.archived | not) | [.full_name, .visibility] | @tsv'
}
# Matched by URL, so webhooks from other services are never touched.
hook_id() { gh api --paginate "repos/$1/hooks" --jq ".[] | select(.config.url == \"$URL\") | .id"; }
# This output ends up in the systemd journal, keep private names out of it.
label() { if [ "$2" = public ]; then echo "$1"; else echo "(private repository)"; fi; }

sync() {
  local secret
  secret=$(sed -n 's/^GITHUB_WEBHOOK_SECRET=//p' .env)
  [ ${#secret} -ge 32 ] || { echo "GITHUB_WEBHOOK_SECRET is missing from .env" >&2; exit 1; }
  while IFS=$'\t' read -r repo vis; do
    [ -z "$(hook_id "$repo")" ] || continue
    # Through stdin, so the secret is not in the process list.
    gh api "repos/$repo/hooks" --method POST --silent --input - <<JSON
{"name": "web", "active": true, "events": ["push", "pull_request", "repository"],
 "config": {"url": "$URL", "content_type": "json", "insecure_ssl": "0", "secret": "$secret"}}
JSON
    echo "created: $(label "$repo" "$vis")"
  done < <(repos)
}

redeliver() {
  local since
  # GNU date syntax. This runs on the server, it won't work on macOS.
  since=$(date -u -d '3 days ago' +%Y-%m-%dT%H:%M:%SZ)
  while IFS=$'\t' read -r repo vis; do
    for hook in $(hook_id "$repo"); do
      # A redelivery keeps its guid: resend only guids that never succeeded.
      gh api "repos/$repo/hooks/$hook/deliveries?per_page=100" --jq "
        [.[] | select(.delivered_at > \"$since\")] | group_by(.guid)[]
        | select(all(.[]; .status_code < 200 or .status_code >= 300)) | .[0].id" |
        while read -r id; do
          gh api --method POST --silent "repos/$repo/hooks/$hook/deliveries/$id/attempts"
          echo "resent: $(label "$repo" "$vis")"
        done
    done
  done < <(repos)
}

status() {
  while IFS=$'\t' read -r repo vis; do
    id=$(hook_id "$repo")
    if [ -z "$id" ]; then echo "$(label "$repo" "$vis"): no webhook"; continue; fi
    echo "$(label "$repo" "$vis"): $(gh api "repos/$repo/hooks/$id/deliveries?per_page=1" \
      --jq '.[0] | "\(.event) \(.status_code) \(.delivered_at)"')"
  done < <(repos)
}

remove() {
  while IFS=$'\t' read -r repo vis; do
    for id in $(hook_id "$repo"); do
      gh api --method DELETE --silent "repos/$repo/hooks/$id"
      echo "removed: $(label "$repo" "$vis")"
    done
  done < <(repos)
}

test_push() { gh api --method POST --silent "repos/$1/hooks/$(hook_id "$1")/tests"; }

case "${1:-}" in
  sync | redeliver | status | remove) "$1" ;;
  test) test_push "${2:?usage: webhooks.sh test owner/repo}" ;;
  *) sed -n '2,14s/^# \{0,1\}//p' "$0"; exit 2 ;;
esac
