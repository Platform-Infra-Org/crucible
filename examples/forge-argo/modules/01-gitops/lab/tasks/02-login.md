# Open the door

Argo CD's own command line talks to the cluster directly here (core mode), so there is no password. It finds Argo CD
through your kubectl context, which already points at your namespace (`kubectl config view --minify` shows it). Log in:

```bash
argocd login --core
argocd app list
```

When `argocd app list` answers (an empty list is fine), choose **Check**.
