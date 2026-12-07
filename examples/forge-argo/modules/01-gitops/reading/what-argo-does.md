# What Argo CD does

In a forge, the pattern on the bench is the truth: every blade is judged against it. GitOps works the same way. The
files in git say what should run on the cluster, and a tool keeps the cluster matching them.

Argo CD is that tool. It runs inside the cluster and watches two things: your git repository and the live objects.

- **Application.** One object that says "take the manifests at this repository, this revision and this path, and put
  them in that namespace of that cluster". It is a custom resource, so you create it like any other object.
- **Sync.** Argo CD applies what git says to the cluster. Until you sync, nothing changes. An Application can also be
  set to sync on its own.
- **Sync status.** `Synced` means the cluster matches git. `OutOfSync` means it does not.
- **Health.** `Healthy` means the deployed things are running as they should. It is separate from sync status: an
  Application can be `Synced` and still not `Healthy`.
- **Drift.** Someone changes a live object by hand, with `kubectl scale` say. Git has not changed, so the cluster has
  drifted from it. Argo CD shows the Application as `OutOfSync`, and a sync puts it back.

In the lab you install Argo CD, point it at a public example repository, sync it, then cause drift on purpose and
heal it.
