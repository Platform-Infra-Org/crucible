---
title: Cluster labs
roles: [author]
order: 25
---
# Cluster labs

A cluster lab installs Helm charts on a Kubernetes cluster the trainee picks from their own kubeconfig, through their
laptop agent: a kind cluster on the laptop or a remote one. It costs nothing in Crucible. Add one with the **Cluster
lab** block, then fill in the charts.

Where the install offers it, trainees can pick **Crucible's cluster** instead: the same lab runs there unchanged, in a
private virtual cluster (a vCluster) of the trainee's own. See [On Crucible's cluster](#on-crucibles-cluster).

To try a lab you are writing, `crucible agent cluster up` makes a kind cluster called `crucible` on your laptop (it
needs only Docker), and the agent offers it under **Run it on**. `crucible agent cluster down` removes it. Trainees
without a cluster are pointed to the same command.

## The lab file

```yaml
runtime: cluster
cluster:
  charts:                     # installed in this order into the lab's namespace, removed in reverse
    - name: shop              # the Helm release name
      path: charts/shop       # a folder in this lab with a Chart.yaml
      values: values/shop.yaml   # optional
      timeout: 5m             # how long helm --wait may take; 5m if left out
  cluster_wide: false         # true: the charts create cluster-wide things; the trainee agrees first
terminals:
  - { name: shell }           # every terminal opens in the toolbox
tasks:
  - id: t1
    instructions: tasks/01.md
    check: { script: checks/01.sh }
  - id: t2
    instructions: tasks/02.md
    check: { ready: [shop] }  # or ready: all
```

- **Paths and timeouts.** Chart paths and values files use only letters, digits, `.`, `_`, `-` and `/`. A timeout is at
  least `1s`, and a lab's timeouts add up to at most `12m` (three charts at the default 5m are too many: shorten them).
- **The namespace.** Each lab gets its own, `lab-<id>`. Charts use `.Release.Namespace` as usual. The lab acts with
  the trainee's rights on the cluster they pick, so they need to be able to create namespaces and install into them
  (a cluster from `crucible agent cluster up` gives them everything). A `cluster_wide` lab needs rights to create its cluster-wide
  resources too; say so in the lab's instructions for trainees using a shared cluster. The full list of rights is in
  [Clusters for cluster labs](/docs/admins/clusters-for-cluster-labs).
- **The toolbox.** Terminals, setup scripts and checks run in a container with `kubectl`, `helm`, `k9s`, `jq` and
  `crucible ready`, pointed at the trainee's cluster, with `LAB_NAMESPACE`, `LAB_ID` and `LAB_RELEASES` set. There
  is no `service` or `run_in` to name.
- **Ready checks.** `check: { ready: [shop] }` passes when every resource of the release is ready: deployments,
  stateful sets and daemon sets rolled out, jobs complete, pods ready, volume claims bound, services with a ready
  endpoint. A failing one says what isn't ready: `deployment/shop: 1 of 3 updated` while a rollout is stuck (on a bad
  image, say), `deployment/shop: 2 of 3 ready` while pods start. Scripts can run `crucible ready shop` too.
- **Release health.** The lab page shows each release under **On your cluster** as Ready, Starting or Failing.
- **Dependencies.** A chart may depend on others pinned to an exact version from `https://`, `oci://` or a
  `file://` folder in the lab; they are fetched when the lab starts.
- **Cluster-wide resources.** CRDs, ClusterRoles, StorageClasses and the like need `cluster_wide: true`. Lint warns,
  and the agent refuses a lab whose rendered charts create them without it. Helm never deletes CRDs from a chart's
  `crds/` folder, so they stay on the cluster after the lab: say so in the instructions.
- **Results are self-reported**, as for laptop labs: they come from the trainee's machine. On Crucible's cluster
  they are not.

## On Crucible's cluster

Nothing in the lab file changes. The charts install into `lab-<id>` inside a virtual cluster made for the lab, the
toolbox and checks run on Crucible's side, and ending the lab deletes the virtual cluster with everything in it.

- **Cluster-wide resources work.** The trainee is the virtual cluster's administrator, so CRDs, cluster roles and
  extra namespaces are fine, and they go when the lab ends. A chart that creates them still needs `cluster_wide: true`.
- **No `LoadBalancer` or `NodePort` services.** They would open a port on Crucible's node, so the cluster refuses
  them. Use a `ClusterIP` service and reach it from the toolbox (`kubectl port-forward`, or its DNS name).
- **Images must be pullable from Crucible's node.** Name images from registries the install can reach (the
  install's firewall may allow only some); an image only on the trainee's laptop won't do.
- **Room is limited.** A lab, its virtual cluster and toolbox included, shares 0.75 CPU and 2 GiB of memory in
  requests, 40 pods, and 5 volume claims of 10 GiB in all. A container that names no resources asks for 50m CPU and
  64 MiB and may use 500m and 512 MiB; none may use more than 2 CPUs and 2 GiB. Pods past these are refused, so the
  chart's install times out. When Crucible's node itself is full, the lab fails to start with a "no room" message.
- **Size it yourself.** Add `cluster.resources` to `lab.yaml` to choose how much room the lab gets. Every field is
  optional and takes the default when left out:

  ```yaml
  cluster:
    resources:
      cpu: 750m           # CPU the lab asks for in all (default 750m, at least 250m)
      memory: 2Gi         # memory it asks for (default 2Gi, at least 768Mi)
      cpu_limit: 8        # most CPU it may use (default 8)
      memory_limit: 8Gi   # most memory it may use (default 8Gi)
      storage: 10Gi       # volume space (default 10Gi)
      pods: 40            # 5 to 200 (default 40)
  ```

  This sizes labs on Crucible's cluster only; labs on the trainee's own cluster ignore it. A request must not be more
  than its limit. The virtual cluster, its DNS and the toolbox need 250m CPU, 768Mi and 5 pods
  of any lab, so `crucible lint` refuses less, naming the field and the floor. A lab that asks for more than the default
  in any value (CPU, memory, either limit, storage or pods) waits for an approver. One above the
  install's ceiling for a single lab (4 CPU, 8Gi, limits of 16 CPU and 16Gi, 100 pods and 50Gi of storage unless the
  install changes it) is refused, naming the value: *This lab asks for 12Gi of memory; Crucible's cluster allows at
  most 8Gi per lab. Tell the training's editors.* A lab whose CPU and memory don't fit what the cluster has free right
  now is refused too, at start and again when an approved lab starts.
- **Namespace only.** Set `cluster.isolation: namespace` and the charts install straight into the lab's namespace on
  Crucible's cluster, with no virtual cluster. The default, `vcluster`, is unchanged. Choose `namespace` for a lab
  that needs only its own namespace (a chart, a few pods, `kubectl` on what it made): it starts faster and asks for
  less. The trainee has rights in that namespace only, so they can't create namespaces, read nodes, or create
  cluster-wide resources, and `crucible lint` refuses `cluster_wide: true` with it. A lab that asks the trainee to do
  any of those needs `vcluster`. Its charts may make workloads, services, config maps, secrets, volume claims,
  service accounts, Roles and RoleBindings in the namespace, but not Endpoints, NetworkPolicies, Ingresses or Gateway API routes:
  a chart that makes one fails with Kubernetes' own *forbidden* message, which the lab's error shows. Its defaults are 250m CPU, 512Mi, limits of 2 CPUs and 2Gi, 5Gi of storage and 10
  pods; the least `crucible lint` accepts is 100m CPU, 128Mi and 2 pods (what the lab's toolbox needs). Any request
  above the default waits for an approver, as for a vCluster lab.
- **Open a service in the browser.** Add up to 3 `web` entries to offer a Service to the trainee (on Crucible's
  cluster only; labs on the trainee's own cluster ignore them):

  ```yaml
  cluster:
    web:
      - {name: shop, service: shop, port: 8080}   # name: lowercase DNS label, at most 15 characters, unique
  ```

  `service` is the Service's name in the lab's namespace (at most 39 characters in a vCluster lab) and `port` is from
  1 to 65535. In a vCluster lab with `web` entries, a Service without a selector (endpoints written by hand) gets
  no endpoints on Crucible's cluster, so nothing reaches it, the web entry's own Service included.
- **No `ExternalName` Services on Crucible's cluster** (as a web entry's backend one would let the proxy reach any
  address). In a namespace lab a chart that makes one fails with *a lab's Service may not be of type ExternalName*;
  in a vCluster lab it exists inside the vCluster but never reaches Crucible's cluster, so nothing behind it works.
  Labs on the trainee's own cluster may use them.
- **A few at a time.** Only a set number of labs (3 unless the install changes it) run on Crucible's cluster at once.
  Past that, a start is refused with *Crucible's cluster is full right now (3 labs running). Try again later, or pick
  a cluster of your own.* A lab with `isolation: namespace` has its own, higher cap (8 unless the install changes it)
  and is refused with *Crucible's cluster is running as many namespace labs as it allows (8). Try again when one
  ends.* A class that runs a hosted lab together should plan for it, or use their own clusters.
- **No way out to private networks.** Pods reach the internet and each other, never the node, the cloud's metadata
  service or other labs.
