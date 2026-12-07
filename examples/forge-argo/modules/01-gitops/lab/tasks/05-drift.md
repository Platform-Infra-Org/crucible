# Throw it off the pattern

Change the live deployment by hand, so the cluster no longer matches git: scale `guestbook-ui` in the `guestbook`
namespace to three replicas.

Then ask Argo CD to look: `argocd app get guestbook --refresh`. It should report `OutOfSync`. Choose **Check** while it does.
