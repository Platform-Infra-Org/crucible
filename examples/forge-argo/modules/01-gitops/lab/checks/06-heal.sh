#!/usr/bin/env bash
set -euo pipefail
# Argo CD (core mode) reads its namespace from kubectl context; the kubeconfig may be read-only, so work on a copy.
export KUBECONFIG_COPY=$(mktemp)
kubectl config view --raw --minify > "$KUBECONFIG_COPY"
export KUBECONFIG="$KUBECONFIG_COPY"
kubectl config set-context --current --namespace "$LAB_NAMESPACE" >/dev/null
export ARGOCD_OPTS="--core"
st=$(kubectl -n "$LAB_NAMESPACE" get application guestbook -o jsonpath='{.status.sync.status}')
[ "$st" = "Synced" ] || { echo "guestbook is ${st:-unknown}; sync it back."; exit 1; }
echo "git and the cluster agree again."
