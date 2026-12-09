# Hosted cluster labs (vCluster on Crucible's cluster)

Adds a second place a `runtime: cluster` lab can run: **Crucible's own cluster**, inside a virtual cluster (vCluster)
in the lab's namespace. It extends the 2026-10-11 spec (`2026-10-11-cluster-labs-on-your-cluster-design.md`) and
does not replace it: a trainee's own cluster through the laptop agent stays exactly as it is. Owner's decisions,
2026-11-30/12-01: Argo CD (and other cluster) labs should run where trainees already are, without a laptop cluster;
plain namespaces are too narrow (no CRDs, no cluster roles, one shared Argo CD version), so each hosted lab gets a
vCluster. Dependency versions are kept current with Renovate.

## Goal

A trainee opens a cluster lab and picks **Crucible's cluster** in the existing *Run it on* picker. Nothing to
install, no agent needed. Crucible creates the lab namespace on its cluster, starts a vCluster there, installs the
lab's Helm charts into it with the same toolbox and script a laptop uses, and serves terminals and checks from the
server. The trainee is cluster-admin inside the vCluster (CRDs, namespaces, cluster roles all work) and nothing on
the host cluster outside `lab-<id>`. Ending the lab deletes the namespace and everything with it.

Success: Forge 101's existing cluster lab and a new Argo CD lab run unchanged on Crucible's cluster; a trainee
creates a CRD and a namespace inside their vCluster; a pod they create can reach neither IMDS, the host API, other
labs, nor the node; a `LoadBalancer` or `NodePort` service is refused; the host cluster has no trace of the lab after
it ends.

## Decisions

| Question | Decision |
|---|---|
| Replace or add | Add. `runtime: cluster` labs run on the trainee's cluster (agent) **or** Crucible's cluster (hosted). Lab content does not change. |
| Isolation | One vCluster per lab, in `lab-<id>`. Not a plain namespace (rejected: no CRDs or cluster-scoped objects, Argo CD only namespaced, one shared CRD version). Not k3s-in-dind (rejected: needs privileged containers inside sysbox, heavier). |
| vCluster version | Chart `vcluster` **0.37.7** from `https://charts.loft.sh`, image `ghcr.io/loft-sh/vcluster-oss` (never the pro image), default distro (k8s). Pinned in the toolbox image; bumped by Renovate. |
| How it is installed | A one-shot **installer pod** in the lab namespace runs `helm upgrade --install` of the chart baked into the toolbox image, with values baked beside it. Crucible itself never runs Helm, never holds the chart's rights and never reads a secret. |
| Who may do what on the host | Crucible's service account gains only: create `serviceaccounts` and `rolebindings` in `lab-*` namespaces, `bind` on the one ClusterRole `crucible-vcluster`, and `get` on the `default/kubernetes` endpoints. The installer gets `crucible-vcluster` bound in its own namespace only. The vCluster gets the Role its chart creates, in its own namespace only. No ClusterRole or ClusterRoleBinding per lab. |
| Choosing it | The *Run it on* picker lists **Crucible's cluster** first when the server offers it; the agent's contexts follow. Stored as the reserved context name `crucible-hosted`; an agent context with that name is hidden. |
| Cluster-wide consent | Not asked for the hosted choice: cluster-wide objects live in the vCluster and go with it. Still asked for a trainee's own cluster. |
| Self-reported | Hosted labs are not self-reported: checks run on the server. |
| Cost | $0, like agent cluster labs: the node is a fixed cost. Capacity is bounded by per-lab quotas; a full node fails the start with the existing "no room" error. A price per hour comes with autoscaled nodes (out of scope). |
| Cluster capacity | Hosted labs can never starve Crucible or each other: (1) each lab is held by its quota and limit range; (2) at most `hostedClusterLabs.maxLabs` hosted labs (default 3) run at once, counted by the server under a lock at start, and a start past it is refused with a plain message; (3) Crucible's own pods (API, Postgres, backup) get PriorityClass `crucible-platform` (value 1000000) and stay Guaranteed QoS, so a lab pod can never keep them from scheduling and is evicted first under pressure; no lab pod may take that class or a system one (quota `lab-reserved-priorities`, §1). Owner's request, 2026-12-02. |
| Lifecycle | TTL, idle timeout, schedules and the kill switch apply as for every lab. Hosted labs do not sleep with the platform (only aws labs do): ruling 2026-12-02, they **end at bedtime** with end reason `bedtime`, once every aws lab sleeps (the node stops next and a vCluster can't survive it), and the bedtime reaches `asleep` only when they are gone. None starts during a bedtime. A hosted lab approved or running after hosted labs are switched off is told *Crucible's cluster isn't available on this server any more. End this lab and start it on a cluster of your own.* |
| Turning it on | Off by default. Helm value `hostedClusterLabs.enabled` (sets `CRUCIBLE_HOSTED_CLUSTER_LABS=1`, the RBAC, the admission rules and the ClusterRole); on AWS, `hosted_cluster_labs = true` in `crucible.tfvars`, then `crucible aws up`. Needs `toolboxImage` and the lab cluster (`CRUCIBLE_LAB_CLUSTER=1`). |
| Argo CD UI | Out of scope here. The CLI works (`argocd login --core` or `--port-forward` in the toolbox). A browser route through `crucible aws connect` is a later spec. |
| Autoscaling | Out of scope. Start with the node's spare room (`instance_type` is already a variable); a Cluster Autoscaler worker group is a later spec. |

## 1. What runs in `lab-<id>`

Created by Crucible, in this order (the first four exactly as today's lab namespaces, with hosted values):

1. **Namespace** `lab-<id>`, label `crucible.io/lab=<id>`, Pod Security `enforce: baseline`, always (also on a dev
   cluster that runs workspace labs privileged: nothing hosted needs privilege, so `hostNetwork`, `hostPath` and
   privileged pods synced out of the vCluster are refused).
2. **ResourceQuota** `lab-quota`: `pods: 40`, `services: 30`, `services.loadbalancers: 0`, `services.nodeports: 0`,
   `persistentvolumeclaims: 5`, `requests.storage: 10Gi`, `requests.cpu: 750m`, `requests.memory: 2Gi`,
   `limits.cpu: "8"`, `limits.memory: 8Gi`, `limits.ephemeral-storage: 20Gi`. The two zeroes are a security rule:
   k3s's servicelb would publish a `LoadBalancer` on the node, and a `NodePort` opens a port on it.
   A second **ResourceQuota** `lab-reserved-priorities` holds `pods: 0` for the priority classes `crucible-platform`,
   `system-cluster-critical` and `system-node-critical` (a `PriorityClass` scope selector), so no lab pod can take
   Crucible's or the system's priority. Every `lab-*` namespace Crucible creates has it, AWS lab workspaces included.
3. **LimitRange** `lab-limits` (container): default limit `cpu 500m, memory 512Mi`, default request `cpu 50m,
   memory 64Mi`, max `cpu 2, memory 2Gi`.
4. **NetworkPolicy** `lab-default-deny` (all pods): ingress only from pods in this namespace; egress to pods in this
   namespace, to kube-dns, and to the internet except `blockedEgress` (unchanged list: link-local and every private
   range). A second policy **`lab-control-api`** selects pods labelled `crucible.io/part=control` and adds egress to
   the host API endpoint only (the address and port read from `default/kubernetes` endpoints at provision time, as
   `/32`).
5. **ServiceAccount** `vcluster-installer` and **RoleBinding** `vcluster-installer` → ClusterRole `crucible-vcluster`.
6. **Installer pod** `vcluster-installer` (label `crucible.io/part=control`, service account `vcluster-installer`,
   the IMDS guard init container, restartPolicy Never, `activeDeadlineSeconds: 600`): the toolbox image runs
   `helm upgrade --install vc /opt/crucible/vcluster/vcluster-<ver>.tgz -n lab-<id> -f
   /opt/crucible/vcluster/values.yaml --set exportKubeConfig.server=https://vc.lab-<id>:443 --wait --timeout 5m`.
   Crucible waits for it with `waitDone`; a failure ends provisioning with its log tail.
7. The **chart's own objects** (made by the installer): service accounts `vc-vc` and `vc-workload-vc`, the config
   secret, Role and RoleBinding `vc-vc`, service `vc`, Deployment `vc` (no persistence makes the chart use a
   Deployment; its pod is labelled `crucible.io/part=control` through the values, so it reaches the host API), and
   the kubeconfig secret `vc-vc`.
8. **Toolbox pod** `lab` (container `toolbox`, the toolbox image, no service-account token, the IMDS guard, an
   `emptyDir` at `/lab`, the secret `vc-vc` mounted read-only at `/vcluster`; at start it copies `/vcluster/config` to
   `/tmp/kubeconfig` (mode 0600) with the current context's namespace set to `lab-<id>`, and is ready once that copy is
   in place, so the trainee's kubectl config commands work as on their laptop): env `KUBECONFIG=/tmp/kubeconfig`,
   `LAB_NAMESPACE=lab-<id>`, `LAB_ID`, `LAB_RELEASES`, `CRUCIBLE_CONTEXT=crucible`, `HOME=/tmp`; runs as a non-root
   user, no privilege escalation, all capabilities dropped.

Then Crucible unpacks the lab bundle into `/lab` (exec `tar`) and runs the **same chart script the agent runs**
inside the toolbox: create and label `lab-<id>` inside the vCluster, render each chart, refuse cluster-scoped kinds
unless the lab declares `cluster_wide`, `helm upgrade --install --wait`. The script lives in one shared package used
by both the agent and the server, so the two paths cannot drift.

**vCluster values** (`deploy/toolbox/vcluster-values.yaml`, baked into the image): the OSS image; no cluster role
(`rbac.clusterRole.enabled: false`) and nothing synced from the host that needs one (storage classes, CSI, nodes,
ingress classes off); no persistence (`emptyDir`, a lab is ephemeral); telemetry off; no chart-made quota, limit
range or network policy (Crucible's apply); syncer and CoreDNS resources sized for the quota; the control-plane pod
label above; CoreDNS forwards to the host's kube-dns (`networking.advanced.fallbackHostCluster`), since its own
`dnsPolicy: Default` would send it to the node's resolver, a private address the lab policy blocks. The image build renders the chart with these values and fails if the output contains a
`ClusterRole`, `ClusterRoleBinding` or any object outside the release namespace.

## 2. Server

- **`HostedClusterRunner`** (internal/labs): creates the objects above through the existing `ClusterRunner`'s
  client and helpers (`waitDone`, `waitReady`, `Destroy`, `Live`, the exec plumbing). `RunScript` and `OpenPTY`
  exec straight into the toolbox container (`bash -s` / `bash -l`), with the same timeout, env and PTY handling as
  today. `Destroy` deletes the namespace. Only the `toolbox` service exists.
- **`ClusterLabRunner`** replaces the bare `AgentClusterRunner` under `runners["cluster"]`: it dispatches on the
  instance's context (`crucible-hosted` → hosted, anything else → agent). `Contexts` puts the hosted entry first
  (`{name: crucible-hosted, server: "", hosted: true}`) and drops any agent context with that name.
  `Available` with no context yet is fine when hosted is on (the picker decides), so a trainee without an agent can
  start a hosted lab. `CheckContext("crucible-hosted")` passes when hosted is on.
- `selfReported` takes the instance: hosted cluster labs are not self-reported. `ReconcileAgent` never ends a hosted
  lab (the laptop does not have it). `reconcileCluster` already removes namespaces whose lab is over, hosted ones
  included.
- `crucible serve`: `CRUCIBLE_HOSTED_CLUSTER_LABS=1` turns it on; it needs `CRUCIBLE_TOOLBOX_IMAGE` and the lab
  cluster, and the server refuses to start otherwise.

## 3. Helm chart and AWS

- `hostedClusterLabs.enabled` (default false): the env var, ClusterRole `crucible-vcluster` (the vCluster chart's
  namespaced Role rules for 0.37.7 plus what Helm needs to install it: service accounts, roles, role bindings,
  deployments, services, secrets, config maps), the extra RBAC for Crucible's service account, and admission
  rules: a role binding Crucible creates must be in a `lab-*` namespace, be named `vcluster-installer`, point at
  ClusterRole `crucible-vcluster` and bind only the service account `vcluster-installer` of the same namespace; a
  service account it creates must be `vcluster-installer` in a `lab-*` namespace. A second policy guards the
  `crucible.io/part` label, which opens the host API: in a `lab-*` namespace only Crucible's service account (the
  installer) and the ReplicaSet controller (the vCluster's Deployment) may create a pod carrying it or add it to a
  pod, so a trainee's pod synced from the vCluster can never claim it. `deploy/helm/test.sh` checks the rendered
  rules; `cluster-check` proves each refusal against a real API server.
- `deploy/aws/main`: variable `hosted_cluster_labs` (bool, default false) → `hostedClusterLabs.enabled` in the helm
  values; `terraform test` covers both values.
- Images the node pulls for a hosted lab (the central firewall must allow them): `ghcr.io` (vCluster, its
  Kubernetes binaries), `registry.k8s.io` or `mirror.gcr.io` (CoreDNS, the rewrite-hosts init image), the toolbox's
  registry, and whatever the lab's charts use (Argo CD: `quay.io`, `ghcr.io`, the chart repo
  `argoproj.github.io`).

## 4. Toolbox image

Adds `git`, the `argocd` CLI (pinned), and the vCluster chart and values under `/opt/crucible/vcluster/`. Every
version is an `ARG` with a Renovate comment.

## 5. UI

- *Run it on* lists **Crucible's cluster** first (label: *Crucible's cluster · nothing to install*), then the
  agent's contexts. With hosted on and no agent, the picker still shows (only the hosted choice) and the lab can
  start; the "agent not connected" line becomes a muted note under the picker, not a blocker.
- The cluster-wide consent box shows only when a trainee's own cluster is picked.
- The remembered pick works as today (`crucible-hosted` is just a name).
- Docs: `docs/user` trainee and author pages say where a cluster lab can run and what the hosted choice gives.

## 6. Renovate

- **This repo:** `renovate.json` at the root: Go modules, npm, GitHub Actions and Dockerfiles out of the box; custom
  regex managers for the toolbox `ARG`s (kubectl, Helm, k9s, argocd, the vCluster chart), `k3s_version` and
  `sysbox_version` in `deploy/aws/main/variables.tf`, and the dind image digest in `internal/labs/cluster_objects.go`.
  Weekly, `minimumReleaseAge: 14 days`, platform updates always reviewed (no automerge), the vCluster chart in its
  own PR labelled to run `cluster-check`.
- **Training repos (lab content):** a ready config and the CI that should run beside it, on a new docs page
  `docs/renovate.html` (one job: keeping lab and platform dependencies current), listed in CLAUDE.md.

## 7. Example: Argo CD lab

`examples/forge-argo`: a training with one module, *GitOps with Argo CD*: a reading, and a cluster lab whose chart
depends on `argo-cd` (pinned) with dex and notifications off, and the ApplicationSet controller at one small replica (the chart always renders its
Service, which must have a ready endpoint for the `ready` check). Tasks: Argo CD is up
(`crucible ready`), log in with the CLI, create an Application from a public example repo, sync it, change and
watch drift. Checks use `kubectl`/`argocd --core` in the toolbox. It passes `crucible lint`; it is not added to the
platform seed (the e2e suites stay as they are).

## 8. Tests

- Unit: the hosted objects (quota zeroes, policies, labels, no token on the toolbox, installer command and its
  id/namespace), the runner against a fake clientset and fake exec (order, failure paths, Destroy), the dispatcher
  (hosted vs agent, contexts list, reserved name hidden, Available without an agent), `selfReported`,
  `ReconcileAgent` leaving hosted labs alone, the shared chart script (agent and server produce the same
  commands), the UI picker and consent rule.
- Helm: `deploy/helm/test.sh` renders with `hostedClusterLabs.enabled` and checks the admission refusals.
- Terraform: `terraform test` for `hosted_cluster_labs`.
- Cluster (kind, `make cluster-check`, build tag `cluster`): `TestHostedClusterLabOnKind` provisions Forge 101's
  cluster lab hosted as the `crucible` service account with the chart's RBAC, then proves: the lab's chart is
  installed in the vCluster; the trainee can create a CRD and a namespace there; a pod in the vCluster reaches
  neither the stand-in IMDS, the probe pod, nor the host API; a `LoadBalancer` service is refused; the host has no
  CRD from the lab; `Destroy` leaves no namespace.
- Renovate: `npx renovate-config-validator` passes for both configs.

## 9. Lab sizes, capacity and approval (owner's request, 2026-12-02)

**Authors choose a size.** A cluster lab may set `cluster.resources` in `lab.yaml`; anything left out takes the
default (ruling 2026-12-02: `cpu 750m, memory 2Gi`, so the default cap of 3 fits the default `t3a.xlarge`:
4000m − 500m system − 750m Crucible = 2750m ≥ 3 × 750m):

```yaml
cluster:
  resources:
    cpu: 750m           # reserved for the lab (quota requests.cpu)       default 750m
    memory: 2Gi         # reserved (requests.memory)                       default 2Gi
    cpu_limit: "8"      # most it may burst to (limits.cpu)                default 8
    memory_limit: 8Gi   # (limits.memory)                                  default 8Gi
    pods: 40            # pods in the lab, the vCluster's own included     default 40
    storage: 10Gi       # volumes (requests.storage)                       default 10Gi
```

`crucible lint` checks each value is a valid Kubernetes quantity, positive, a reservation no larger than its limit,
and `pods` between 5 and 200; `cpu` must be at least 250m and `memory` at least 768Mi (the vCluster, its CoreDNS and
the toolbox need that much), and the error names the field and the floor. The block only sizes hosted labs; on a trainee's own cluster it is ignored (the
namespace there has no quota, as today). The quota of a hosted lab uses the lab's size; the zeroes for
`LoadBalancer`/`NodePort` and the other fixed entries stay.

**What the cluster allows.** The operator sets a per-lab ceiling, `hostedClusterLabs.maxLab` (Terraform
`hosted_cluster_max_lab`), default `cpu 4, memory 8Gi, cpu_limit 16, memory_limit 16Gi, pods 100, storage 50Gi`.
Crucible's view of the cluster, read at the moment it is needed:

- **Allocatable:** the sum of `status.allocatable` over Ready, schedulable nodes.
- **Reserved by labs:** the sum of `spec.hard` requests of every ResourceQuota in `lab-*` namespaces (hosted labs and
  AWS lab workspaces alike).
- **Reserved by Crucible:** the sum of the requests of the pods in Crucible's own namespace.
- **System reserve:** `hostedClusterLabs.systemReserve`, default `cpu 500m, memory 1Gi` (k3s's own pods).
- **Free** = allocatable − the three above.

**Refusals**, each in plain words naming the value: a lab above the ceiling in any value is refused at start
(*This lab asks for 12Gi of memory; Crucible's cluster allows at most 8Gi per lab. Tell the training's editors.*); a
lab whose reservation does not fit what is free is refused (*Crucible's cluster doesn't have room for this lab right
now: it needs 3 CPU and 6Gi of memory, and 1.2 CPU and 2.5Gi are free. Try again later, or pick a cluster of your
own.*), and so is a start past `maxLabs`. The fit is checked again when an approved lab starts provisioning.

**Slots.** A hosted lab holds one of the `maxLabs` slots while it is provisioning, ready or being removed; a request
waiting for an approver holds none. Approving one takes a slot under the same lock a start uses: when the cluster is
full, the approval is refused with *Crucible's cluster is full right now (N labs running). Approve it again when a
lab ends.* and the request stays pending. Two clicks of the same trainee racing for the last slot get the one lab.

**Approval.** A hosted lab of the default size or smaller starts at once (it costs $0). One above the default in
any value (cpu, memory, cpu_limit, memory_limit, storage or pods) waits for an approver (tier `approver`, routed as today; a higher tier from other rules wins). The approver's request card and
the lab's lobby show a **Resources** panel: what the lab asks for (reservation and limits, pods, storage) beside the
per-lab ceiling, and the cluster now: allocatable, reserved by labs, by Crucible and by the system, free, as meters,
plus *N of M hosted labs running*. The trainee's lobby shows the lab's size against the ceiling and whether it fits
now.

**Rights.** Crucible's service account gains read-only `list` on `nodes` and on `resourcequotas` (cluster-wide;
neither holds secrets) and `list` on `pods` in its own namespace only. No write rights change.

## 10. Closing the policy start-up window (found on kind, 2026-12-02)

A NetworkPolicy takes effect a few seconds after a new pod starts. Crucible's own lab pods wait behind the IMDS
guard, but pods a trainee creates inside the vCluster are synced to the host with no guard, so for those seconds
they can reach the node's metadata service. On AWS the node allows a token response two hops away (pods need it
today: the API assumes lab roles with the node role, and the backup job uses it), so a trainee could read the node
role's credentials. The fix does not rely on policy timing:

- The node's metadata hop limit drops to **1**: a token response can no longer reach any pod on the pod network.
- The pods that need the node role, Crucible's API and the backup/restore jobs, run with `hostNetwork: true` and
  `dnsPolicy: ClusterFirstWithHostNet`. They are Crucible's own, in its own namespace, and Pod Security keeps
  `hostNetwork` out of every `lab-*` namespace.
- The node's security group keeps the API's port closed from outside, as today.

What remains in the window: reaching another lab's pod or the host API without credentials for a few seconds.
That is accepted and written in deploy-architecture.html.

## Out of scope

The Argo CD UI in the browser, autoscaled worker nodes and a price per hour, hosted labs sleeping with the platform,

