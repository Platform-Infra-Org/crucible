#!/usr/bin/env bash
set -euo pipefail
# Argo CD (core mode) reads its namespace from the kubectl context, which points at the lab's namespace.
ARGOCD_OPTS="--core" timeout 30 argocd app list >/dev/null || { echo "argocd app list failed. Run: argocd login --core"; exit 1; }
echo "Argo CD answers."
