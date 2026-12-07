# Hand it the pattern

Create an Application called `guestbook` that takes:

- the repository `https://github.com/argoproj/argocd-example-apps`
- the path `guestbook`
- the destination `https://kubernetes.default.svc`, namespace `guestbook`
- the sync option `CreateNamespace=true`, so Argo CD makes the namespace itself

Use `argocd app create`, or write the Application yourself and `kubectl apply` it in `$LAB_NAMESPACE`. Do not sync yet.
Choose **Check** when it exists.
