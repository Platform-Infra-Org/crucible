#!/usr/bin/env bash
set -euo pipefail
st=$(kubectl -n "$LAB_NAMESPACE" get application guestbook -o jsonpath='{.status.sync.status}' 2>/dev/null) || { echo "There's no Application named guestbook yet."; exit 1; }
rep=$(kubectl -n guestbook get deploy guestbook-ui -o jsonpath='{.spec.replicas}' 2>/dev/null || true)
[ -n "$rep" ] && [ "$rep" != 1 ] || { echo "guestbook-ui still has ${rep:-no} replicas set; scale it to three by hand."; exit 1; }
[ "$st" = "OutOfSync" ] || { echo "guestbook is ${st:-unknown}. Refresh so Argo CD notices: argocd app get guestbook --refresh."; exit 1; }
echo "Argo CD sees the drift."
