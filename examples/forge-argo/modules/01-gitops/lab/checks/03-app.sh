#!/usr/bin/env bash
set -euo pipefail
app=$(kubectl -n "$LAB_NAMESPACE" get application guestbook -o json 2>/dev/null) || { echo "No Application named guestbook yet."; exit 1; }
echo "$app" | jq -e '.spec.source.repoURL | sub("\\.git$";"") == "https://github.com/argoproj/argocd-example-apps"' >/dev/null || { echo "guestbook must use the repository https://github.com/argoproj/argocd-example-apps."; exit 1; }
echo "$app" | jq -e '.spec.source.path == "guestbook"' >/dev/null || { echo "guestbook must use the path guestbook."; exit 1; }
echo "$app" | jq -e '.spec.destination.namespace == "guestbook"' >/dev/null || { echo "guestbook must deploy into the namespace guestbook."; exit 1; }
echo "$app" | jq -e '(.spec.syncPolicy.syncOptions // []) | index("CreateNamespace=true")' >/dev/null || { echo "Add the sync option CreateNamespace=true."; exit 1; }
echo "The Application is set."
