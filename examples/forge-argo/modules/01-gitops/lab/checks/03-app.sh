#!/usr/bin/env bash
set -euo pipefail
# Argo CD (core mode) reads its namespace from kubectl context; the kubeconfig may be read-only, so work on a copy.
export KUBECONFIG_COPY=$(mktemp)
kubectl config view --raw --minify > "$KUBECONFIG_COPY"
export KUBECONFIG="$KUBECONFIG_COPY"
kubectl config set-context --current --namespace "$LAB_NAMESPACE" >/dev/null
export ARGOCD_OPTS="--core"
app=$(kubectl -n "$LAB_NAMESPACE" get application guestbook -o json 2>/dev/null) || { echo "No Application named guestbook yet."; exit 1; }
echo "$app" | jq -e '.spec.source.repoURL | sub("\\.git$";"") == "https://github.com/argoproj/argocd-example-apps"' >/dev/null || { echo "guestbook must use the repository https://github.com/argoproj/argocd-example-apps."; exit 1; }
echo "$app" | jq -e '.spec.source.path == "guestbook"' >/dev/null || { echo "guestbook must use the path guestbook."; exit 1; }
echo "$app" | jq -e '.spec.destination.namespace == "guestbook"' >/dev/null || { echo "guestbook must deploy into the namespace guestbook."; exit 1; }
echo "$app" | jq -e '(.spec.syncPolicy.syncOptions // []) | index("CreateNamespace=true")' >/dev/null || { echo "Add the sync option CreateNamespace=true."; exit 1; }
echo "The Application is set."
