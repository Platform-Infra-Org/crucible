# Hosted Cluster Labs Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `runtime: cluster` labs can run on Crucible's own cluster inside a per-lab vCluster, picked as *Crucible's cluster* in the existing picker; plus Renovate for this repo and a docs page for training repos.

**Architecture:** A new `HostedClusterRunner` (internal/labs) builds the lab namespace with hosted quotas and policies, runs a one-shot installer pod that `helm install`s the vCluster chart baked into the toolbox image, starts a toolbox pod holding the vCluster kubeconfig, and runs the same chart script the laptop agent runs (moved to a shared package). A `ClusterLabRunner` dispatcher under `runners["cluster"]` sends `crucible-hosted` labs to it and everything else to the agent. The Helm chart grants Crucible the narrow extra RBAC behind `hostedClusterLabs.enabled`, guarded by admission rules.

**Tech Stack:** Go 1.26, client-go (typed + fake clientset), Helm 3, vCluster chart 0.37.7, React 19 + Vitest, Terraform (mock providers only), kind for the cluster test, Renovate.

**Spec:** `docs/superpowers/specs/2026-12-01-hosted-cluster-labs-design.md`

## Global Constraints

- Never create real AWS resources; Terraform only via `terraform test`/`validate`. Never touch `~/.kube/config` or the kind cluster `platform`; the cluster test uses `KUBECONFIG=.local/kind/admin.kubeconfig` and only the kind cluster `crucible-m4`.
- Docker hygiene: never `docker system prune`/`container prune`; remove only what you created. One heavy suite at a time.
- Shell for builds/tests: `export PATH=$PWD/.local/tools/go/bin:$PWD/.local/tools:$PATH`.
- Commits: `git commit -m "…" -- <paths>` with only your files; never `git add -A`/`commit -a`; trailer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Conventional prefixes (`feat(labs):`, `docs:`, …).
- Tests first for behaviour changes; every security path keeps a test that fails without the fix.
- Any capability change updates `docs/user` in the same commit (`go test ./internal/docs` must pass). UI work follows `.claude/skills/crucible-ui/SKILL.md` and updates it if a pattern changes. Copy is plain, from the user's side.
- Reserved context name: `crucible-hosted` (Go const `labs.HostedContext`). Picker label: `Crucible's cluster · nothing to install`.
- vCluster: chart `vcluster` `0.37.7` from `https://charts.loft.sh`, release name `vc`, image `ghcr.io/loft-sh/vcluster-oss`. Argo CD: chart `argo-cd` `10.18.0` from `https://argoproj.github.io/argo-helm` (appVersion `v3.6.1`); argocd CLI `v3.6.1`.
- Labels: lab label `crucible.io/lab=<id>` (existing `labLabel`); control-plane label `crucible.io/part=control`.
- Hosted quota (`lab-quota`): `pods 40, services 30, services.loadbalancers 0, services.nodeports 0, persistentvolumeclaims 5, requests.storage 10Gi, requests.cpu 1500m, requests.memory 3Gi, limits.cpu 8, limits.memory 8Gi, limits.ephemeral-storage 20Gi`. LimitRange (`lab-limits`, Container): default limit `cpu 500m, memory 512Mi`, default request `cpu 50m, memory 64Mi`, max `cpu 2, memory 2Gi`.
- Crucible never reads a Secret and never runs Helm itself.

## Review Focus

1. A trainee's pod in the vCluster labelled `crucible.io/part=control` must not gain the host-API egress rule → admission refuses it (Task 6 rule, proven in Task 8).
2. A trainee whose laptop agent reconnects must not lose a running hosted lab (`ReconcileAgent`) → Task 5 test.
3. A start request with context `crucible-hosted` on a server with hosted off must be refused, and an agent context literally named `crucible-hosted` must never be listed → Task 5 tests.
4. A hosted lab whose server later has hosted turned off must still be destroyable (namespace delete through `Kube`) → Task 5 test.
5. A vCluster bump that starts needing cluster-wide rights must fail loudly before reaching a node → Task 2 build guard and Task 8 install as the namespaced installer.

---

### Task 1: Shared chart script (`internal/clusterlab`)

**Files:**
- Create: `internal/clusterlab/script.go`, `internal/clusterlab/script_test.go`
- Modify: `internal/agent/cluster.go` (use the package; delete the moved code)

**Interfaces:**
- Produces (package `clusterlab`, import `ap "crucible/internal/agentproto"`):
  - `func Namespace(id string) string` → `"lab-"+id`
  - `func CheckSpec(s ap.ClusterSpec) error` (moved `checkSpec`, same rules, same messages)
  - `func NamespaceScript(id string) string` → the existing `kubectl create namespace … && kubectl label namespace … app.kubernetes.io/managed-by=crucible crucible.lab=<id>` text
  - `func RenderScript(ch ap.Chart, ns string) string` → the existing copy-to-`/tmp/charts`, `helm dependency build`, `helm template --include-crds` text
  - `func CheckRendered(chart string, rendered []byte, clusterWide bool) error` → the existing `kindLine`/`ap.ClusterScopedKinds` refusal, same message
  - `func InstallScript(ch ap.Chart, ns string) string` → the existing `helm upgrade --install … --wait --timeout <n>s`
  - `func UninstallScript(s ap.ClusterSpec, ns string) string` → the existing reverse `helm uninstall …; kubectl delete namespace …` text

- [ ] **Step 1:** Write `script_test.go`: for a spec with charts `web` (path `charts/web`, values `values/web.yaml`, timeout 120) and `db` (no values, 60): `NamespaceScript("abc123abc123")`, `RenderScript`, `InstallScript` and `UninstallScript` return exactly the strings the agent builds today (copy them from `internal/agent/cluster.go` as literal expectations); `CheckRendered("web", []byte("kind: ClusterRole\n"), false)` errors with `chart web creates a ClusterRole, which is cluster-wide, but this lab doesn't declare cluster_wide; tell the training's editors`; with `clusterWide=true` it is nil; `CheckSpec` keeps every existing refusal (move the agent's checkSpec cases if any test them).
- [ ] **Step 2:** Run `go test ./internal/clusterlab/` → FAIL (package missing).
- [ ] **Step 3:** Implement by moving code out of `internal/agent/cluster.go`; the agent calls the package. Behaviour of the agent is unchanged.
- [ ] **Step 4:** `gofmt -l cmd internal; go vet ./internal/...; go test ./internal/clusterlab/ ./internal/agent/` → PASS.
- [ ] **Step 5:** Commit `refactor(agent): the cluster lab chart script lives in internal/clusterlab`.

### Task 2: Toolbox image: git, argocd, the vCluster chart

**Files:**
- Modify: `deploy/toolbox/Dockerfile`
- Create: `deploy/toolbox/vcluster-values.yaml`

**Interfaces:**
- Produces: in the image, `/opt/crucible/vcluster/vcluster-0.37.7.tgz` and `/opt/crucible/vcluster/values.yaml`; `/usr/local/bin/argocd`; `git`. Env `VCLUSTER_CHART=/opt/crucible/vcluster/vcluster-0.37.7.tgz` set in the image so Task 4 does not hard-code the version.

- [ ] **Step 1:** Write `vcluster-values.yaml` with exactly: `controlPlane.statefulSet.image {registry: ghcr.io, repository: loft-sh/vcluster-oss}`, `persistence.volumeClaim.enabled: false`, `pods.labels {crucible.io/part: control}`, resources limits `memory 1Gi, ephemeral-storage 4Gi`, requests `cpu 100m, memory 256Mi, ephemeral-storage 512Mi`; `rbac.clusterRole.enabled: false`; `sync.fromHost` `storageClasses, csiDrivers, csiNodes, csiStorageCapacities, nodes, ingressClasses` all `enabled: false`; `policies.resourceQuota/limitRange/networkPolicy.enabled: false`; `telemetry.enabled: false`. (A copy rendered cleanly during design: `helm template vc vcluster --repo https://charts.loft.sh --version 0.37.7 -n lab-abc -f values.yaml` gives Deployment, Role, RoleBinding, Secret, Service, 2 ServiceAccounts.)
- [ ] **Step 2:** Dockerfile: new `ARG`s, each preceded by a Renovate comment line Task 9 will match (`# renovate: datasource=… depName=…`): `ARGOCD=v3.6.1` (github-releases `argoproj/argo-cd`), `VCLUSTER_CHART=0.37.7` (helm `vcluster`, registryUrl `https://charts.loft.sh`); add `git` to `apk add`; download `argocd-linux-${TARGETARCH}` from the GitHub release; `helm pull vcluster --repo https://charts.loft.sh --version ${VCLUSTER_CHART} -d /opt/crucible/vcluster`; `COPY deploy/toolbox/vcluster-values.yaml /opt/crucible/vcluster/values.yaml`; a build guard `RUN` that `helm template vc <tgz> -n lab-guard -f values.yaml` and fails if the output has `kind: ClusterRole`, `kind: ClusterRoleBinding`, or any `namespace:` other than `lab-guard`. Add Renovate comments to the existing `KUBECTL`, `HELM`, `K9S` ARGs too.
- [ ] **Step 3:** `make toolbox TOOLBOX_TAG=hosted-dev` → builds; then `docker run --rm crucible-toolbox:hosted-dev sh -c 'argocd version --client --short && git --version && ls /opt/crucible/vcluster && echo $VCLUSTER_CHART'` (use the image name `make toolbox` prints) → all present. Prove the guard: temporarily set `rbac.clusterRole.enabled: true` in a scratch copy and run the guard command by hand against it → it fails. Remove the scratch image afterwards (`docker rmi` of the tag you built only).
- [ ] **Step 4:** Commit `feat(toolbox): git, the argocd CLI and the vCluster chart for hosted cluster labs`.

### Task 3: Hosted lab objects (pure)

**Files:**
- Create: `internal/labs/hosted_objects.go`, `internal/labs/hosted_objects_test.go`

**Interfaces:**
- Consumes: `labLabel`, `labPod` (`"lab"`), `blockedEgress`, `imdsGuardContainer()`, `labNamespace`, `validLabID` from `cluster_objects.go`.
- Produces:
  - `const HostedContext = "crucible-hosted"`, `const toolboxContainer = "toolbox"`, `const installerName = "vcluster-installer"`, `const controlLabel = "crucible.io/part"`
  - `type hostedObjects struct { Namespace *corev1.Namespace; Quota *corev1.ResourceQuota; Limits *corev1.LimitRange; Network, ControlAPI *networkingv1.NetworkPolicy; InstallerSA *corev1.ServiceAccount; InstallerBinding *rbacv1.RoleBinding; Installer, Toolbox *corev1.Pod }`
  - `func newHostedObjects(id, toolboxImage string, api netip.AddrPort, releases string, privileged bool) (hostedObjects, error)` — errors on an invalid id or an invalid/unspecified `api`.

- [ ] **Step 1: Write the failing tests** in `hosted_objects_test.go`:
  - quota has exactly the Global Constraints values, including `services.loadbalancers` and `services.nodeports` equal to `0`; limit range defaults as specified.
  - `Network`: selects all pods; ingress only from `podSelector: {}`; egress = same-namespace pods, the kube-dns rule (same as `clusterObjects`), internet `0.0.0.0/0` except `blockedEgress`.
  - `ControlAPI`: selects `crucible.io/part=control`; egress only to `api.Addr()/32` on `api.Port()` TCP; policy type Egress only.
  - Namespace: `pod-security.kubernetes.io/enforce=baseline` unless `privileged`.
  - `InstallerBinding`: name `vcluster-installer`, roleRef ClusterRole `crucible-vcluster`, one subject ServiceAccount `vcluster-installer` in `lab-<id>`.
  - `Installer` pod: name `vcluster-installer`, label `crucible.io/part=control`, SA `vcluster-installer`, `RestartPolicy Never`, `ActiveDeadlineSeconds 600`, init container = `imdsGuardContainer()`, command `helm upgrade --install vc "$VCLUSTER_CHART" -n lab-<id> -f /opt/crucible/vcluster/values.yaml --set exportKubeConfig.server=https://vc.lab-<id>.svc:443 --wait --timeout 5m` run through `sh -c`, `TerminationMessagePolicy FallbackToLogsOnError`.
  - `Toolbox` pod: name `lab`, container `toolbox`, image = toolboxImage, `AutomountServiceAccountToken false`, `EnableServiceLinks false`, no `crucible.io/part` label, IMDS guard init container, volumes `/lab` emptyDir and secret `vc-vc` at `/vcluster` read-only, env `KUBECONFIG=/vcluster/config`, `LAB_NAMESPACE=lab-<id>`, `LAB_ID`, `LAB_RELEASES=<releases>`, `CRUCIBLE_CONTEXT=crucible`, `HOME=/tmp`; security context runAsNonRoot uid/gid 65532, fsGroup 65532, no privilege escalation, drop ALL; command `sleep infinity`.
  - an invalid id (`"../x"`) and a zero `netip.AddrPort{}` both error.
- [ ] **Step 2:** `go test ./internal/labs/ -run Hosted` → FAIL.
- [ ] **Step 3:** Implement `newHostedObjects`. Reuse the kube-dns rule by extracting it from `clusterObjects` into `func dnsEgress() networkingv1.NetworkPolicyEgressRule` (no behaviour change there).
- [ ] **Step 4:** `go test ./internal/labs/ -run 'Hosted|Cluster'` → PASS.
- [ ] **Step 5:** Commit `feat(labs): the objects a hosted cluster lab runs in`.

### Task 4: `HostedClusterRunner`

**Files:**
- Create: `internal/labs/hosted.go`, `internal/labs/hosted_test.go`
- Modify: `internal/labs/cluster.go`, `internal/labs/cluster_exec.go` (exec takes a container)

**Interfaces:**
- Consumes: Task 1 package; Task 3 `newHostedObjects`, `HostedContext`, `toolboxContainer`, `installerName`; `ClusterRunner` (`Client`, `waitDone`, `waitReady`, `Destroy`, `Live`, `poll`), `Bundle(lab.Dir, "cluster")`, `tailOf`.
- Produces:
  - `execFunc` becomes `func(ctx context.Context, ns, pod, container string, cmd []string, o remotecommand.StreamOptions) error`; existing callers pass `labContainer`.
  - `type HostedClusterRunner struct { Kube *ClusterRunner; Toolbox string }`
  - `func (h *HostedClusterRunner) Available(*Instance) error` (nil)
  - `func (h *HostedClusterRunner) ProvisionLab(ctx context.Context, inst *Instance, lab *content.Lab) error`
  - `func (h *HostedClusterRunner) Provision(context.Context, *Instance, []byte, string) error` (error: provisions through ProvisionLab)
  - `func (h *HostedClusterRunner) Destroy(ctx context.Context, inst *Instance) error` (= `Kube.Destroy`)
  - `func (h *HostedClusterRunner) RunScript(ctx context.Context, inst *Instance, s ScriptSpec) (ScriptResult, error)`
  - `func (h *HostedClusterRunner) OpenPTY(ctx context.Context, inst *Instance, service string, cols, rows int) (PTY, error)`

- [ ] **Step 1: Failing tests** with `fake.NewSimpleClientset()` (seed `default/kubernetes` Endpoints `10.0.0.5:6443`), a fake exec recording `(pod, container, cmd)`, and a reactor that marks pods: installer `Succeeded`, `lab` Ready. Assert:
  - creation order: namespace, quota, limits, both policies, SA, binding, installer pod, then `lab` pod after the installer succeeded; the ControlAPI policy targets `10.0.0.5/32:6443`.
  - exec into `lab`/`toolbox`: first `tar xzf - -C /lab` with the bundle on stdin, then `sh -c` of `clusterlab.NamespaceScript`, then per chart `RenderScript` → `CheckRendered` → `InstallScript`, in chart order.
  - installer `Failed` with message `boom` → `ProvisionLab` errors containing `boom` and no `lab` pod is created.
  - a chart rendering `kind: CustomResourceDefinition` without `cluster_wide` → error from `CheckRendered`.
  - `RunScript` execs container `toolbox` with `timeout -s KILL <secs> env K=V… bash -s` (env keys sorted), script on stdin; timeout and exit-code mapping identical to `ClusterRunner.RunScript` (copy its existing test cases); service other than `toolbox` errors.
  - `OpenPTY` execs `bash -l` with a TTY in `toolbox`.
  - `Destroy` deletes `lab-<id>`; missing namespace is success.
  - missing `default/kubernetes` endpoints → provision fails with `hosted cluster labs: cannot read the Kubernetes API address`.
- [ ] **Step 2:** `go test ./internal/labs/ -run 'Hosted'` → FAIL.
- [ ] **Step 3:** Implement. Read the API address from `Endpoints("default").Get("kubernetes")` (first address, port named `https`). Factor the shared run-a-script core out of `ClusterRunner.RunScript` so both runners use it; `realExec` uses the passed container. Ignore `AlreadyExists` on each create as `ClusterRunner.provision` does. Wrap errors from installer failure as `installing the virtual cluster: <tail>`.
- [ ] **Step 4:** `go test -race ./internal/labs/` → PASS; `go vet -tags cluster ./internal/labs` → clean.
- [ ] **Step 5:** Commit `feat(labs): run cluster labs in a vCluster on Crucible's cluster`.

### Task 5: Dispatcher, service rules, serve wiring, user docs

**Files:**
- Create: `internal/labs/clusterlab_runner.go`, `internal/labs/clusterlab_runner_test.go`
- Modify: `internal/agentproto/proto.go` (`KubeContext.Hosted bool \`json:"hosted,omitempty"\``), `internal/labs/service.go` (`selfReported`, `ReconcileAgent`), `cmd/crucible/serve.go`, `docs/user/…` (the trainee page on labs and `docs/user/authors/cluster-labs.md`), `internal/labs/service_test.go` or a new `hosted_service_test.go`

**Interfaces:**
- Consumes: `AgentClusterRunner`, Task 4 `HostedClusterRunner`.
- Produces: `type ClusterLabRunner struct { Agent AgentClusterRunner; Hosted *HostedClusterRunner; Kube *ClusterRunner }` implementing every interface `AgentClusterRunner` satisfies today (find them: `Runner`, `labProvisioner`, `contextRunner`, and any other assertion or type switch on it in `internal/labs` and `cmd/crucible`), dispatching on `inst.ClusterContext == HostedContext`; `func selfReported(runtime, clusterContext string) bool`.

- [ ] **Step 1: Failing tests:**
  - `Contexts(u)` with hosted on = `[{crucible-hosted, "", hosted:true}]` + agent contexts minus any named `crucible-hosted`; with hosted off = agent contexts minus `crucible-hosted`.
  - `CheckContext(u, "crucible-hosted")`: nil when hosted on; error `"Crucible's cluster isn't offered on this server; pick a cluster from your kubeconfig"` when off, even if the agent reports a context with that name.
  - `Available(&Instance{UserID: u})` (no context) is nil with hosted on and the agent offline; with hosted off it is the agent's `errAgentOffline`.
  - `Available`, `ProvisionLab`, `RunScript`, `OpenPTY`, `Destroy` go to the hosted runner for `crucible-hosted` and to the agent otherwise (fakes record which).
  - `Destroy` of a `crucible-hosted` instance with `Hosted == nil` but `Kube` set deletes the namespace; with both nil returns an `apperr.Unavailable` error.
  - `selfReported("cluster", "crucible-hosted") == false`, `selfReported("cluster", "kind-dev") == true`, `selfReported("local", "") == true`, `selfReported("aws", "") == false`.
  - Service (DB test, existing harness): `ReconcileAgent(user, [])` ends an agent cluster lab with `agent_restarted` but leaves a `ready` lab with `cluster_context = 'crucible-hosted'` untouched.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement. `ReconcileAgent` query adds `AND NOT (runtime = 'cluster' AND cluster_context = 'crucible-hosted')` (check the column name in the schema). `serve.go`: `CRUCIBLE_HOSTED_CLUSTER_LABS=1` requires `CRUCIBLE_TOOLBOX_IMAGE` and the lab cluster (`kube != nil`), else `crucible serve` exits with `CRUCIBLE_HOSTED_CLUSTER_LABS needs CRUCIBLE_TOOLBOX_IMAGE and CRUCIBLE_LAB_CLUSTER=1`; `runners["cluster"]` becomes the dispatcher (`Kube` always set when the lab cluster is, so turning hosted off still cleans up). Log `hosted cluster labs enabled (vCluster on Crucible's cluster)`.
- [ ] **Step 4:** Docs: trainee page: where a cluster lab can run (your cluster via the agent, or *Crucible's cluster*: nothing to install, a private virtual cluster you are admin of, removed when the lab ends, checks run on the server); author page `cluster-labs.md`: the same lab runs hosted unchanged, charts may use CRDs inside the vCluster, `LoadBalancer`/`NodePort` services are refused there, images must be pullable from the node. `go test ./internal/docs`.
- [ ] **Step 5:** `go test -race ./internal/labs/ ./internal/docs/ ./cmd/...` → PASS. Commit `feat(labs): pick Crucible's cluster for a cluster lab`.

### Task 6: Helm chart, admission rules, AWS variable, operator docs

**Files:**
- Modify: `deploy/helm/crucible/values.yaml`, `templates/rbac.yaml`, `templates/crucible.yaml`, `deploy/helm/test.sh`, `deploy/aws/main/variables.tf`, `deploy/aws/main/main.tf`, `deploy/aws/main/main.tftest.hcl`, `deploy/aws/main/crucible.tfvars` (commented example line), `docs/deploy-architecture.html`, `docs/aws-deploy.html`, `docs/runbooks/aws.md`

- [ ] **Step 1:** `deploy/helm/test.sh` cases first (render with `--set hostedClusterLabs.enabled=true` and without): enabled renders env `CRUCIBLE_HOSTED_CLUSTER_LABS=1`; ClusterRole `crucible-vcluster`; Crucible's ClusterRole gains `serviceaccounts` create, `rolebindings` create, `clusterroles` `bind` with `resourceNames: [crucible-vcluster]`; a Role + RoleBinding in `default` granting `get` on `endpoints` `resourceNames: [kubernetes]`; the admission validations below are present; disabled renders none of them. Run → FAIL.
- [ ] **Step 2:** `values.yaml`: `hostedClusterLabs: { enabled: false }`. Enabled requires `clusterLabs.enabled` and `toolboxImage` (`fail` in the template with a plain message otherwise).
- [ ] **Step 3:** ClusterRole `crucible-vcluster` rules = the vCluster 0.37.7 Role rules (configmaps, secrets, services, pods, pods/attach, pods/portforward, pods/exec, persistentvolumeclaims: create/delete/patch/update/get/list/watch; pods/status, pods/ephemeralcontainers: patch/update; apps statefulsets/replicasets/deployments: get/list/watch/patch/update; endpoints, pods/log: get/list/watch; events (core and events.k8s.io): create/get/list/watch; endpoints: create/delete/patch/update; discovery.k8s.io endpointslices: create/list/get/delete/patch/update/watch; coordination.k8s.io leases: all seven; snapshot.storage.k8s.io volumesnapshots: create/delete/patch/update/get/list) plus what Helm needs to install it: `serviceaccounts` and rbac `roles`, `rolebindings` (create/get/list/delete/update/patch), apps `deployments` create/delete.
- [ ] **Step 4:** Admission (extend `crucible-labs-only`, which matches only Crucible's service account): add CREATE on `serviceaccounts` and `rbac.authorization.k8s.io/rolebindings`; validations: a service account must be named `vcluster-installer`; a role binding must be named `vcluster-installer`, `roleRef.kind == 'ClusterRole' && roleRef.name == 'crucible-vcluster'`, exactly one subject of kind ServiceAccount named `vcluster-installer` in `request.namespace`. New `ValidatingAdmissionPolicy` + binding `crucible-lab-control-label` (all users, pods CREATE and UPDATE, namespaces starting `lab-`): the pod may carry `crucible.io/part` only if `request.userInfo.username` is `system:serviceaccount:<release ns>:crucible`, `system:serviceaccount:kube-system:replicaset-controller` or `system:kube-controller-manager`, or on UPDATE the label is unchanged from `oldObject`. Message: `only Crucible may mark a lab pod as part of the lab's control plane`.
- [ ] **Step 5:** `deploy/aws/main`: `variable "hosted_cluster_labs" { type = bool, default = false }` → helm values `hostedClusterLabs = { enabled = var.hosted_cluster_labs }`; `main.tftest.hcl` asserts both values; commented example in `crucible.tfvars`.
- [ ] **Step 6:** Docs: `deploy-architecture.html` (hosted cluster labs: the objects in `lab-<id>`, who holds which rights, the label guard, capacity on the node); `aws-deploy.html` + `docs/runbooks/aws.md` (turn it on with `hosted_cluster_labs = true` then `crucible aws up`; firewall hosts to allow: `ghcr.io` and `pkg-containers.githubusercontent.com`, `registry.k8s.io`, `mirror.gcr.io`, `quay.io`, `argoproj.github.io`, `charts.loft.sh` only if building the toolbox there; how to check: start a hosted lab, `kubectl -n lab-<id> get pods`).
- [ ] **Step 7:** `bash deploy/helm/test.sh` and `cd deploy/aws/main && terraform test` → PASS. Commit `feat(deploy): hostedClusterLabs turns on cluster labs on Crucible's cluster`.

### Task 7: Picker UI

**Files:**
- Modify: `web/src/types.ts` (`KubeContext.hosted?: boolean`), `web/src/components/ClusterPick.tsx`, `web/src/components/ClusterPick.test.tsx`, `web/src/lib/cluster.ts`, `web/src/lib/cluster.test.ts`, `web/src/pages/Lab.tsx` (only if the consent/ready call changes), `.claude/skills/crucible-ui/SKILL.md` (the *Pick before start* row)

- [ ] **Step 1: Failing tests:** the hosted option renders first as `Crucible's cluster · nothing to install`; agent contexts keep `name · server`; with only the hosted context the picker renders (not the "agent doesn't see a cluster" line); the consent checkbox shows only when the picked context is not hosted; `clusterReady(contexts, 'crucible-hosted', true, false) === true`, `clusterReady(contexts, 'kind-dev', true, false) === false`; `pickContext` with no memory and only the hosted option preselects it.
- [ ] **Step 2:** `cd web && npx vitest run src/components/ClusterPick.test.tsx src/lib/cluster.test.ts` → FAIL.
- [ ] **Step 3:** Implement. The cluster-wide consent rule moves into `clusterReady` (consent needed only for a non-hosted pick); `ClusterPick` shows the box only then. Update the skill's *Pick before start* row in the same commit.
- [ ] **Step 4:** `cd web && npm test && npx tsc -b && npm run build && npm run lint` → PASS. Commit `feat(web): Crucible's cluster in the cluster picker`.

### Task 8: Cluster test on kind

**Files:**
- Create: `internal/labs/hosted_integration_test.go` (build tag `cluster`)
- Modify: `scripts/cluster-check.sh`

- [ ] **Step 1:** `cluster-check.sh`: render the chart with `--set hostedClusterLabs.enabled=true --set clusterLabs.enabled=true --set toolboxImage=crucible-toolbox:e2e` in `render()`; build the toolbox before the Go cluster tests (move `make toolbox TOOLBOX_TAG=e2e` up) and `kind load docker-image` it into `crucible-m4`; run `go test -tags cluster -run TestHostedClusterLabOnKind -count=1 -timeout 25m -v ./internal/labs/` with `CRUCIBLE_TEST_KUBECONFIG`, `CRUCIBLE_TEST_TOOLBOX`, `CRUCIBLE_TEST_PROBE_IP`, `CRUCIBLE_CLUSTER_PRIVILEGED=1`.
- [ ] **Step 2:** `TestHostedClusterLabOnKind` (skips without `CRUCIBLE_TEST_KUBECONFIG`), as the `crucible` service account: provision Forge 101's cluster lab (`examples/forge-101/modules/03-cluster-heat/lab`, loaded through `content`) with a fresh lab id; then through `RunScript` in the toolbox: its charts are `deployed` (`helm list -n lab-<id>`); `kubectl create namespace scratch` and applying a small CRD succeed; a pod in the vCluster cannot reach `169.254.169.254:80`, `$CRUCIBLE_TEST_PROBE_IP:80`, nor `kubernetes.default.svc.cluster.local` of the **host** (use the host API ClusterIP from the probe setup); `kubectl create service loadbalancer lb --tcp=80` leads to no host Service (quota refusal visible in the vCluster events or the synced object absent after 30 s); a vCluster pod labelled `crucible.io/part=control` is refused or never appears on the host with that label (`kubectl get pods -n lab-<id> -l crucible.io/part=control` on the host lists only the vCluster's own pod); the host has no CRD named like the test CRD. Also, as the `crucible` service account: creating a RoleBinding to `cluster-admin` in a `lab-` namespace is refused, and a ServiceAccount named other than `vcluster-installer` is refused. `Destroy` → namespace gone within 3 min.
- [ ] **Step 3:** Run `KEEP=1 KEYCLOAK_PORT=8082 make cluster-check` once end to end; iterate on failures against the kept cluster with just the Go test. Expected: `🔥 Cluster check passed.` Clean up: `kind delete cluster --name crucible-m4` only if KEEP was used, and remove the e2e toolbox image you built.
- [ ] **Step 4:** Commit `test(labs): a hosted cluster lab on kind, isolation included`.

### Task 9: Renovate

**Files:**
- Create: `renovate.json`, `docs/renovate.html`
- Modify: `deploy/aws/main/variables.tf` (Renovate comments on `k3s_version`, `sysbox_version`), `internal/labs/cluster_objects.go` (Renovate comment on `labImage`), `CLAUDE.md` (docs list entry), `deploy/toolbox/Dockerfile` only if Task 2's comment format needs adjusting

- [ ] **Step 1:** `renovate.json`: `extends: ["config:recommended"]`, `schedule: ["before 6am on monday"]`, `timezone: "Asia/Jerusalem"`, `minimumReleaseAge: "14 days"`, `automerge: false`, `labels: ["dependencies"]`; `customManagers` (regex) for: `deploy/toolbox/Dockerfile` lines `# renovate: datasource=(?<datasource>\S+) depName=(?<depName>\S+)( registryUrl=(?<registryUrl>\S+))?\nARG \w+=(?<currentValue>\S+)`; `deploy/aws/main/variables.tf` (`# renovate:` comment then `default = "<v>"`) for `k3s-io/k3s` and `nestybox/sysbox`; `internal/labs/cluster_objects.go` `labImage` (`docker` datasource, value + digest); `packageRules`: group `argoproj/argo-cd` updates; the `vcluster` chart gets label `run-cluster-check`; Go modules `postUpdateOptions: ["gomodTidy"]`.
- [ ] **Step 2:** Validate: `npx --yes --package renovate@41 renovate-config-validator renovate.json` → `Config validated successfully`. If the major is unavailable, use the newest major that is at least 14 days old and say so in the report.
- [ ] **Step 3:** `docs/renovate.html` (same look as `docs/ssm-access.html`): one job: keeping dependencies current. Sections: what Renovate is and why; **this repo** (what it watches, how a PR is checked, `run-cluster-check` for vCluster bumps, what a reviewer reads); **training repos** (the lab content on the git platform): a ready `renovate.json` (`helmv3` for `modules/*/lab/**/Chart.yaml`, `helm-values` for image tags, a regex manager for raw manifest URLs like `https://raw.githubusercontent.com/argoproj/argo-cd/v3.6.1/manifests/install.yaml`, group Argo CD chart + images, `minimumReleaseAge: 14 days`, automerge patch only), and a CI workflow example that downloads the `crucible` release binary and runs `crucible lint .`, plus an optional kind smoke test; **step-by-step for the platform team**: install the Renovate app on the Crucible repo and each training repo, add the files, require the CI check in branch protection, who reviews which PRs, what to do on a major Argo CD or vCluster bump. Validate the training-repo JSON with the same validator (write it to a scratch file). Add the page to CLAUDE.md's docs list.
- [ ] **Step 4:** Commit `chore: Renovate for this repo, and a guide for training repos`.

### Task 10: Example Argo CD training

**Files:**
- Create: `examples/forge-argo/` (`training.yaml`, `modules/01-gitops/module.yaml`, a reading, `lab/lab.yaml`, `lab/charts/argocd/Chart.yaml` + `values.yaml`, `lab/checks/*.sh`) — copy the layout of `examples/forge-101` and its cluster module.

- [ ] **Step 1:** Training `forge-argo`, title *Forge Argo: GitOps with Argo CD*; one module *GitOps with Argo CD*: a short reading (what Argo CD does, Application, sync, drift), and a `runtime: cluster` lab, `cluster_wide: true`, `ttl: 2h`, `idle_timeout: 30m`, one chart `argocd` depending on `argo-cd` `10.18.0` from `https://argoproj.github.io/argo-helm` with `dex.enabled: false`, `notifications.enabled: false`, `applicationSet.replicas: 0` (or the chart's equivalent switch), timeout `10m`.
- [ ] **Step 2:** Tasks with checks (toolbox, `bash`): (1) Argo CD is up — `crucible ready`; (2) log in — the trainee runs `argocd login --core` and `argocd app list` works (check: `argocd --core app list` exits 0); (3) create Application `guestbook` from `https://github.com/argoproj/argocd-example-apps` path `guestbook` into namespace `guestbook` with `CreateNamespace=true` (check: the Application exists with that source); (4) sync it — check `status.sync.status == Synced` and `status.health.status == Healthy` via `kubectl get application guestbook -n argocd -o json | jq`; (5) drift — scale the deployment by hand, check Argo CD reports `OutOfSync`, then sync back. Hints for each.
- [ ] **Step 3:** `make build && ./bin/crucible lint examples/forge-argo` → clean. Do not add it to `examples/platform`.
- [ ] **Step 4:** Commit `feat(examples): Forge Argo, a GitOps lab with Argo CD`.

### Task 11: Hosted labs can't use up the cluster

**Files:**
- Modify: `internal/labs/service.go` (Start), `internal/labs/clusterlab_runner.go` (cap field), `cmd/crucible/serve.go`, `deploy/helm/crucible/values.yaml`, `templates/crucible.yaml`, `templates/postgres.yaml`, `templates/backup.yaml`, new `templates/priorityclass.yaml`, `deploy/helm/test.sh`, `deploy/aws/main/{variables.tf,main.tf,main.tftest.hcl}`, `scripts/cluster-check.sh` (apply the priority class too), `docs/deploy-architecture.html`, `docs/aws-deploy.html`, `docs/user/authors/cluster-labs.md` and the trainee page
- Test: `internal/labs/hosted_service_test.go` (or the existing service test file)

**Interfaces:**
- Consumes: `ClusterLabRunner` (Task 5), `HostedContext`.
- Produces: `ClusterLabRunner.MaxHosted int` (0 = no hosted labs allowed only if Hosted is nil; with Hosted set, 0 means the default 3); env `CRUCIBLE_HOSTED_CLUSTER_MAX_LABS` (positive integer, default 3); Helm `hostedClusterLabs.maxLabs: 3`; Terraform `hosted_cluster_max_labs` (number, default 3).

- [ ] **Step 1: Failing tests (DB harness):** with `MaxHosted = 2` and two hosted rows in `provisioning`/`ready`, a third hosted `Start` returns `apperr.Conflict` with `Crucible's cluster is full right now (2 labs running). Try again later, or pick a cluster of your own.`; an agent-cluster start for the same user still succeeds; rows in `destroyed`/`failed` don't count; two concurrent hosted starts with one slot left produce exactly one lab (serialize with `pg_advisory_xact_lock` around count + insert, or the repo's existing locking pattern if one fits).
- [ ] **Step 2:** `crucible serve` parses `CRUCIBLE_HOSTED_CLUSTER_MAX_LABS` (refuse non-positive or non-integer with `CRUCIBLE_HOSTED_CLUSTER_MAX_LABS must be a positive whole number`); test it.
- [ ] **Step 3:** Helm: `templates/priorityclass.yaml` renders PriorityClass `crucible-platform` (value `1000000`, `globalDefault: false`, description `Crucible itself: schedules ahead of labs`) always; API, Postgres and backup pods set `priorityClassName: crucible-platform`; `hostedClusterLabs.maxLabs` → env when hosted is on. `deploy/helm/test.sh` asserts all of it. `cluster-check.sh` applies the priority class alongside rbac.yaml.
- [ ] **Step 4:** Terraform `hosted_cluster_max_labs` → `hostedClusterLabs.maxLabs`; `terraform test` covers it.
- [ ] **Step 5:** Docs: deploy-architecture (capacity: per-lab quota, the cap, priority), aws-deploy (how to size `hosted_cluster_max_labs` to the node: about 3 GiB of requests per lab, 16 GiB on the default t3a.xlarge → 3), author/trainee pages (the "full" message). `go test ./internal/docs`.
- [ ] **Step 6:** `go test -race ./internal/labs/ ./cmd/...`, `bash deploy/helm/test.sh`, `terraform test` → PASS. Commit `feat(labs): a cap on hosted labs, and Crucible schedules ahead of them`.

### Task 12: Lab sizes in `lab.yaml`, used by the hosted quota

**Files:**
- Modify: `internal/content/types.go` (the cluster block), `internal/content/load.go` (lint), `internal/content/load_test.go`, `internal/labs/hosted_objects.go` + test, `internal/labs/hosted.go`, `docs/user/authors/cluster-labs.md`

**Interfaces:**
- Produces: `content.LabResources struct { CPU, Memory, CPULimit, MemoryLimit, Storage string; Pods int }` with yaml keys `cpu, memory, cpu_limit, memory_limit, storage, pods`, as `content.Cluster.Resources *LabResources`; in `labs`: `type Resources struct { CPU, Memory, CPULimit, MemoryLimit, Storage resource.Quantity; Pods int64 }`, `func DefaultResources() Resources` (1500m, 3Gi, 8, 8Gi, 10Gi, 40), `func ResourcesOf(lab *content.Lab) Resources` (defaults for anything unset); `newHostedObjects` takes a `Resources` and builds the quota's `requests.cpu/memory`, `limits.cpu/memory`, `requests.storage`, `pods` from it (other entries unchanged).
- [ ] **Step 1: Failing tests:** lint accepts the spec's example block and an absent block; refuses, with the file and field named: an invalid quantity (`memory: lots`), zero or negative, `cpu` > `cpu_limit`, `memory` > `memory_limit`, `pods: 0` and `pods: 201`. `ResourcesOf` fills defaults per field. The hosted quota of a lab with `memory: 6Gi, memory_limit: 12Gi, pods: 60` carries exactly those; a lab without the block gets today's quota (the existing quota test still passes).
- [ ] **Step 2–4:** implement, `go test ./internal/content/ ./internal/labs/`, author docs (the block, defaults, that it sizes hosted labs only, that larger than default needs an approver and above the ceiling is refused), `go test ./internal/docs`, commit `feat(content): cluster labs choose their size`.

### Task 13: Capacity: ceiling, fit, approval

**Files:**
- Create: `internal/labs/capacity.go`, `internal/labs/capacity_test.go`
- Modify: `internal/labs/service.go` (quote/Start), `internal/labs/approvals.go` (re-check at provision after approval), `internal/labs/clusterlab_runner.go`, `cmd/crucible/serve.go`, `deploy/helm/crucible/{values.yaml,templates/rbac.yaml,templates/crucible.yaml}`, `deploy/helm/test.sh`, `deploy/aws/main/{variables.tf,main.tf,main.tftest.hcl}`, `scripts/cluster-check.sh` (one capacity read as the crucible SA), `docs/deploy-architecture.html`, `docs/aws-deploy.html`

**Interfaces:**
- Consumes: Task 12 `Resources`, `ResourcesOf`; Task 11's cap.
- Produces: `type ResourcePair struct { CPUMilli, MemoryBytes int64 }`; `type Capacity struct { Allocatable, Labs, Crucible, System, Free ResourcePair; HostedRunning, HostedMax int }`; `func (c *ClusterRunner) Capacity(ctx context.Context, crucibleNS string, system ResourcePair) (Capacity, error)`; `func CheckCeiling(r, ceiling Resources) error` (message names the first value over, e.g. `This lab asks for 12Gi of memory; Crucible's cluster allows at most 8Gi per lab. Tell the training's editors.`); `func CheckFit(r Resources, c Capacity) error` (`Crucible's cluster doesn't have room for this lab right now: it needs 3 CPU and 6Gi of memory, and 1.2 CPU and 2.5Gi are free. Try again later, or pick a cluster of your own.`); `func AboveDefault(r Resources) bool` (reservation cpu or memory above the default); `ClusterLabRunner` gains `Ceiling Resources`, `System ResourcePair`, `CrucibleNamespace string`; JSON for the UI: `type CapacityView struct { Requested, Ceiling ResourcesView; Cluster *Capacity; Fits bool }` with `ResourcesView` as plain strings (`cpu`, `memory`, `cpu_limit`, `memory_limit`, `storage`, `pods`) and `Capacity` numbers in millicores/bytes.
- [ ] **Step 1: Failing tests:** `Capacity` against a fake clientset with 2 nodes (one NotReady, one cordoned, one Ready with 4 CPU / 16Gi allocatable), quotas in `lab-a`, `lab-b` and one in a non-lab namespace (ignored), and pods in `crucible` → exact sums and Free; `CheckCeiling` per field; `CheckFit` fits/doesn't; quote/Start (DB harness): a default-size hosted lab is `TierAuto`, a lab above default is `TierApprover` (a higher tier from other rules wins), a lab over the ceiling or not fitting is refused with the messages above; an agent-cluster lab is unaffected by all of it; an approved oversize lab whose fit is gone at provision fails with the fit message.
- [ ] **Step 2:** Config: env `CRUCIBLE_HOSTED_CLUSTER_MAX_LAB` (`cpu=4,memory=8Gi,cpu_limit=16,memory_limit=16Gi,pods=100,storage=50Gi`, any subset; defaults as listed) and `CRUCIBLE_HOSTED_CLUSTER_SYSTEM_RESERVE` (`cpu=500m,memory=1Gi`); invalid values stop `crucible serve` with a message naming the variable. Helm `hostedClusterLabs.maxLab` / `.systemReserve` → those env vars; Terraform `hosted_cluster_max_lab` (map of strings, default as listed) → helm. RBAC when hosted is on: ClusterRole rules `list` on `nodes` and `resourcequotas`; a Role in the release namespace with `list` on `pods`. `deploy/helm/test.sh` and `terraform test` assert them.
- [ ] **Step 3:** Expose: `ModuleLab` (lobby) gets `capacity *CapacityView` for a cluster lab when hosted is on (Requested, Ceiling, Fits; `Cluster` only for users who may approve it); the approvals list/detail for a pending hosted cluster lab carries the full `CapacityView`. Find the existing approval view struct and add the field there.
- [ ] **Step 4:** `cluster-check.sh`: the hosted integration test (Task 8's) also reads `Capacity` as the crucible SA and asserts Allocatable > 0 and the hosted lab's quota appears in Labs. Docs. `go test -race ./internal/labs/ ./cmd/...`, `bash deploy/helm/test.sh`, `terraform test` → PASS. Commit `feat(labs): hosted labs fit the cluster, and approvers see the room`.

### Task 14: Resources panel in the UI

**Files:**
- Create: `web/src/components/ResourcesPanel.tsx` + test, `web/src/lib/resources.ts` + test (formatting: millicores → `1.5 CPU`, bytes → `2.5 GiB`)
- Modify: `web/src/types.ts`, the approvals page/card that shows a pending lab request, `web/src/pages/Lab.tsx` (lobby), `.claude/skills/crucible-ui/SKILL.md`, `docs/user` (approver and trainee pages)

- [ ] **Step 1: Failing tests:** `ResourcesPanel` renders *Asks for* (reservation, limits, pods, storage) beside *Most per lab*; with a `cluster`, four meters (*Reserved by labs*, *by Crucible*, *by the system*, *Free*) each as `x of y` text plus a `meter` (no colour-only meaning), and `N of M hosted labs running`; a value over the ceiling is marked with the word *Over the limit*; `fits: false` shows *Doesn't fit right now*. Formatting helpers exact (`1500 → "1.5 CPU"`, `3221225472 → "3 GiB"`).
- [ ] **Step 2:** Wire it into the approval card for hosted cluster lab requests and into the lab lobby when `capacity` is present (trainees see their lab's size, the ceiling and whether it fits; the cluster breakdown only when the server sends it). Follow the crucible-ui skill (a `section.panel` with an `h2`/`h5`, `dl.facts`, `meter`), add the pattern row to SKILL.md.
- [ ] **Step 3:** `cd web && npm test && npx tsc -b && npm run build && npm run lint`; `go test ./internal/docs`. Commit `feat(web): approvers and trainees see a lab's size and the cluster's room`.

### Task 15: Design critique and UX pass on the new UI

**Files:**
- Modify (only if the critique finds something): `web/src/components/ClusterPick.tsx`, `web/src/components/ResourcesPanel.tsx`, the approval card, `web/src/pages/Lab.tsx`, `web/src/theme/app.css`, their tests, `.claude/skills/crucible-ui/SKILL.md`, `docs/user`
- Create: `docs/superpowers/reviews/2026-12-02-hosted-labs-ui-review.md` (the critique and what was changed)

- [ ] **Step 1:** Invoke the `design-critique` and `ux-research` skills (Skill tool) and read `.claude/skills/crucible-ui/SKILL.md`.
- [ ] **Step 2:** Start the local stack with hosted labs shown: `go run ./cmd/crucible local up --keycloak-port 8082 && docker restart crucible-local-api-1` (the compose stack has no lab cluster, so for screens that need hosted data use the Vite dev server against fixtures or the component tests' fixtures rendered in a scratch page; never touch `~/.kube/config` or the kind cluster `platform`). Screenshot, in Forge, Anvil, Parchment and High Contrast, at desktop and 390px width: the *Run it on* picker (hosted only; hosted + agent contexts; cluster-wide lab with a non-hosted pick), the lab lobby with the Resources panel (fits / doesn't fit / over the limit), and the approval card for an oversize hosted lab. Keep screenshots in the scratchpad, not the repo.
- [ ] **Step 3:** Critique each screen per the design-critique framework (heuristics, UX laws, copy from the user's side, hierarchy, accessibility: contrast, meters not colour-only, keyboard order, screen-reader labels) and the approver's and trainee's task flows per ux-research (can an approver decide in one look? does a trainee know why a lab won't start and what to do?). Write findings with severity to the review file.
- [ ] **Step 4:** Fix every severity 3–4 finding and the cheap severity 1–2 ones, tests first where behaviour changes, following the crucible-ui skill; update SKILL.md and docs/user where a pattern or wording changes. Re-screenshot the fixed screens.
- [ ] **Step 5:** `cd web && npm test && npx tsc -b && npm run build && npm run lint`; `go test ./internal/docs`. Commit `fix(web): hosted lab screens after a design critique` (and the review file with `docs:`).

### Task 16: No pod on the pod network can reach the node's metadata

**Files:**
- Modify: `deploy/aws/main/main.tf` (`http_put_response_hop_limit = 1`), `deploy/aws/main/main.tftest.hcl`, `deploy/helm/crucible/templates/crucible.yaml` and `templates/backup.yaml` (and any restore job template) — `hostNetwork: true`, `dnsPolicy: ClusterFirstWithHostNet`, `deploy/helm/test.sh`, `docs/deploy-architecture.html`, `docs/aws-deploy.html`, `docs/runbooks/aws.md`, the comment in `internal/labs/aws_integration_test.go`/`hosted_integration_test.go` that names the window

- [ ] **Step 1: Failing tests:** `terraform test` asserts the node's `metadata_options.http_put_response_hop_limit == 1` and `http_tokens == "required"`; `deploy/helm/test.sh` asserts the API Deployment and the backup (and restore) pod specs set `hostNetwork: true` and `dnsPolicy: ClusterFirstWithHostNet`, and that no other template sets `hostNetwork`.
- [ ] **Step 2:** Implement. Check the API's container port does not clash with anything on the node (k3s, Traefik on 80/443, kubelet 10250) and that the Service/Ingress still route to it; check the node security group does not open that port. If the API's port must change, do it in the chart and say so.
- [ ] **Step 3:** Docs: deploy-architecture (why hop limit 1, which pods run on the host network and why, the remaining start-up window), aws-deploy + runbook (upgrading an existing node: `crucible aws up` changes the metadata option in place; how to check: from a lab pod `curl -sm3 -X PUT http://169.254.169.254/latest/api/token -H 'X-aws-ec2-metadata-token-ttl-seconds: 60'` gets no answer, while `crucible aws status` still shows healthy backups and lab starts). Real-AWS verification is a by-hand step for the operator.
- [ ] **Step 4:** `bash deploy/helm/test.sh`, `terraform test`, `go test ./internal/awsops/...` → PASS. Commit `fix(deploy): no pod on the pod network can reach the node's metadata`.
