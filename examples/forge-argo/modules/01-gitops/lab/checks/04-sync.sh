#!/usr/bin/env bash
set -euo pipefail
app=$(kubectl -n "$LAB_NAMESPACE" get application guestbook -o json 2>/dev/null) || { echo "There's no Application named guestbook yet."; exit 1; }
sync=$(jq -r '.status.sync.status // "Unknown"' <<<"$app"); health=$(jq -r '.status.health.status // "Unknown"' <<<"$app")
[ "$sync" = Synced ] && [ "$health" = Healthy ] || { echo "guestbook is $sync and $health; it needs to be Synced and Healthy."; exit 1; }
echo "guestbook is Synced and Healthy."
