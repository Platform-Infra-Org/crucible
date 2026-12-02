# Open the door

Argo CD's own command line talks to the cluster directly here (core mode), so there is no password. It finds Argo CD
through your kubectl context, so make a private copy of your kubeconfig that points at your namespace, then log in:

```bash
kubectl config view --raw --minify > /tmp/kc && export KUBECONFIG=/tmp/kc
kubectl config set-context --current --namespace "$LAB_NAMESPACE"
argocd login --core
argocd app list
```

Keep using this terminal for the rest of the lab. When `argocd app list` answers (an empty list is fine), choose
**Check**.
