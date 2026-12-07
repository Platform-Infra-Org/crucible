#!/usr/bin/env bash
set -euo pipefail
st=$(kubectl -n "$LAB_NAMESPACE" get application guestbook -o jsonpath='{.status.sync.status}')
[ "$st" = "Synced" ] || { echo "guestbook is ${st:-unknown}; sync it back."; exit 1; }
echo "git and the cluster agree again."
