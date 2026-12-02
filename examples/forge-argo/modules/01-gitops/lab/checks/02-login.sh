#!/usr/bin/env bash
set -euo pipefail
# Argo CD (core mode) reads its namespace from the kubectl context; the kubeconfig may be read-only, so work on a copy.
kc=$(mktemp); trap 'rm -f "$kc"' EXIT
kubectl config view --raw --minify > "$kc"
KUBECONFIG="$kc" kubectl config set-context --current --namespace "$LAB_NAMESPACE" >/dev/null
KUBECONFIG="$kc" ARGOCD_OPTS="--core" timeout 30 argocd app list >/dev/null || { echo "argocd app list failed. Run: argocd login --core, with kubectl pointed at your namespace."; exit 1; }
echo "Argo CD answers."
