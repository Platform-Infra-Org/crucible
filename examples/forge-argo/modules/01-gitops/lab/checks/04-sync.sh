#!/usr/bin/env bash
set -euo pipefail
# Argo CD (core mode) reads its namespace from kubectl context; the kubeconfig may be read-only, so work on a copy.
export KUBECONFIG_COPY=$(mktemp)
kubectl config view --raw --minify > "$KUBECONFIG_COPY"
export KUBECONFIG="$KUBECONFIG_COPY"
kubectl config set-context --current --namespace "$LAB_NAMESPACE" >/dev/null
export ARGOCD_OPTS="--core"
st=$(kubectl -n "$LAB_NAMESPACE" get application guestbook -o json 2>/dev/null | jq -r '[.status.sync.status // "Unknown", .status.health.status // "Unknown"] | join(" ")') || st="missing missing"
[ "$st" = "Synced Healthy" ] || { echo "guestbook is ${st% *} and ${st#* }; it needs to be Synced and Healthy."; exit 1; }
echo "guestbook is Synced and Healthy."
