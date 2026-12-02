#!/usr/bin/env bash
set -euo pipefail
# Argo CD (core mode) reads its namespace from kubectl context; the kubeconfig may be read-only, so work on a copy.
export KUBECONFIG_COPY=$(mktemp)
kubectl config view --raw --minify > "$KUBECONFIG_COPY"
export KUBECONFIG="$KUBECONFIG_COPY"
kubectl config set-context --current --namespace "$LAB_NAMESPACE" >/dev/null
export ARGOCD_OPTS="--core"
timeout 30 argocd app list >/dev/null || { echo "argocd app list failed. Run: argocd login --core, with kubectl pointed at your namespace."; exit 1; }
echo "Argo CD answers."
