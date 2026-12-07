# Namespace-only hosted labs and lab web UIs — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Hosted cluster labs that run straight in their namespace (no vCluster), sized and shown honestly, and lab web
UIs reached through the existing SSM tunnel, routed by the Gateway API with a forwardAuth check against Crucible.

**Architecture:** `cluster.isolation: namespace` makes `HostedClusterRunner` skip the installer and vCluster and bind a
namespace-scoped ClusterRole to the toolbox's service account; quotas, fit, ceiling, approval and a per-kind cap keep
the node from being overcommitted; quota status and metrics.k8s.io feed a `usage` view. `cluster.web` entries become
an HTTPRoute + Traefik forwardAuth Middleware per lab, attached to one Gateway from the Helm chart; Crucible's
`/api/lab-web/auth` turns a 60 s token into a host-only cookie and re-checks the lab page's permission on every request.

**Tech Stack:** Go 1.26 (client-go, dynamic client for Gateway API and Traefik objects, pgx, goose), React 19 + Vite,
Helm, Terraform (mock providers only), kind, Traefik chart 34.2.0 / image 3.3.6, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-06-namespace-labs-and-lab-web-design.md` (builds on
`docs/superpowers/specs/2026-12-01-hosted-cluster-labs-design.md`). Exact values live in the spec; tasks cite sections.

## Global Constraints

- Never create real AWS resources; Terraform only with mock providers (`terraform test`, `validate`).
- Never touch `~/.kube/config` or the kind cluster `platform`; kind work uses `KUBECONFIG=.local/kind/admin.kubeconfig` and cluster `crucible-m4` only.
- Docker hygiene: never `docker system prune`/`container prune`, never remove others' containers/images/volumes; clean only what you created (build cache and dangling images are OK). One heavy suite at a time.
- Commits: pathspec form `git commit -m "…" -- <paths>`, never `git add -A`/`commit -a`, never rewrite history or push. Trailer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- Toolchain: `export PATH=$PWD/.local/tools/go/bin:$PWD/.local/tools:$PATH` before Go/kind/terraform.
- Tests first for behaviour changes; every security or money path keeps a test that fails without the fix.
- A capability change updates `docs/user` in the same commit (`go test ./internal/docs`); a UI pattern change updates `.claude/skills/crucible-ui/SKILL.md` in the same commit; use the crucible-ui skill for UI work.
- Copy is plain and from the user's side; colours from tokens only; strict CSP (no inline scripts, no external hosts).
- Migrations: next free number (`00038`), always a Down.
- Default `cluster.isolation` is `vcluster`; no existing lab changes behaviour.
- Namespace defaults (spec §1.3): cpu `250m`, memory `512Mi`, cpu_limit `2`, memory_limit `2Gi`, pods `10`, storage `5Gi`; floor cpu ≥ `100m`, memory ≥ `128Mi`, pods ≥ `2`. vCluster values unchanged.
- Caps: vCluster `maxLabs` default 3; namespace `maxNamespaceLabs` default `8` (`CRUCIBLE_HOSTED_CLUSTER_MAX_NAMESPACE_LABS`, Terraform `hosted_cluster_max_namespace_labs`); same advisory lock.
- Lab web: address `<name>-<id>.<domain>` (spec §2.2); token 60 s; cookie `crucible_lab_web` host-only, `HttpOnly`, `SameSite=Lax`, `Secure` on https, 8 h; Gateway `crucible-labs`, listener port `8000`, label `crucible.io/lab-web: "true"`; Middleware `lab-web-auth`; routes `web-<name>`; NetworkPolicy `lab-web`; vCluster backend `<service>-x-lab-<id>-x-vc`.
- The Traefik version on kind must match k3s `v1.34.1+k3s1`'s bundled one (chart 34.2.0, image 3.3.6); Renovate must not bump it on its own.

## Review Focus

1. A trainee in a namespace lab widening their own fence: creating a NetworkPolicy, Ingress, HTTPRoute, Middleware, RoleBinding to a stronger role, or editing quota/limits — every one must be refused (kind test asserts each).
2. A lab UI reached by someone who may not see the lab, after the lab ends, or with another lab's cookie or token — must get 401/404, never the app (unit and kind).
3. Two namespace-lab starts racing for the last slot of their cap, and a vCluster start not consuming a namespace slot (and vice versa) — per-kind counting under one lock (unit with Postgres).
4. A lab without metrics-server, or a metrics read failing: the lab page still loads with `live: null` (unit).
5. A vCluster lab with a web entry: the route's backend is the synced service name, and the trainee cannot get a host Ingress through vCluster (kind).

---

### Task 1: lab.yaml `isolation` and `web`, with per-kind sizes in lint

**Files:** `internal/content/types.go`, `internal/content/load.go`, `internal/content/load_test.go` (or the lab lint test file in use), `internal/content/blocks/fields.go`, `docs/user/authors/cluster-labs.md`.

**Interfaces — Produces:**
- `content.ClusterLab.Isolation string` (`yaml:"isolation"`: `""`/`"vcluster"`/`"namespace"`), `content.ClusterLab.Web []content.LabWeb` with `LabWeb{Name, Service string; Port int}` (`yaml:"name"`, `"service"`, `"port"`).
- `func (c *ClusterLab) NamespaceOnly() bool`.
- `content.DefaultNamespaceLabResources` (map like `DefaultLabResources`), `content.DefaultNamespaceLabPods = 10`, `content.MinNamespaceLabResources`, `content.MinNamespaceLabPods = 2`.
- `func DefaultsFor(namespaceOnly bool) (map[string]string, int)` used by lint and by `labs` (Task 2).

- [ ] Tests first: isolation unknown value → error; `namespace` + `cluster_wide: true` → the spec §1 message; namespace floor messages for cpu/memory/pods (say "what the lab's toolbox needs", not "virtual cluster"); request-above-default-limit check uses the kind's defaults; web: >3 entries, duplicate name, name not a DNS label or > 15 chars, service not a DNS-1035 label, port outside 1–65535 → each an error naming the field; a valid namespace lab with two web entries loads clean.
- [ ] Implement; block field descriptions for `ClusterLab.isolation` and `ClusterLab.web` (+ `LabWeb.*` if the blocks catalog lists nested fields — follow how `resources` is described).
- [ ] Authors' doc: when to choose `namespace`, what the trainee can and can't do there, its defaults and floor, and `web` (offered on Crucible's cluster only).
- [ ] `go test ./internal/content/... ./internal/docs`, `gofmt -l`, commit.

### Task 2: per-kind defaults, approval and caps

**Files:** `internal/labs/hosted_resources.go`, `internal/labs/capacity.go`, `internal/labs/service.go`, `internal/labs/approvals.go`, `internal/labs/clusterlab_runner.go`, `internal/db/migrations/00038_lab_cluster_isolation.sql`, `cmd/crucible/serve.go`, `deploy/helm/crucible/values.yaml`, `deploy/helm/crucible/templates/crucible.yaml`, `deploy/helm/test.sh`, `deploy/aws/main/{variables.tf,main.tf,main.tftest.hcl,terraform.tfvars.example}`, tests in `internal/labs/*_test.go`, `docs/user` approvers/admins pages that state caps.

**Interfaces — Consumes:** Task 1's `NamespaceOnly()`, `DefaultsFor`.
**Produces:**
- `func DefaultResourcesFor(namespaceOnly bool) Resources`; `DefaultResources()` stays = vCluster defaults; `ResourcesOf(lab)` fills gaps from the lab's kind; `AboveDefault(r Resources, namespaceOnly bool) bool`.
- `lab_instances.cluster_isolation text NOT NULL DEFAULT ''`; hosted inserts set `vcluster`/`namespace`.
- `hostedCountSQL` takes the isolation as a parameter; `hostedSlot(ctx, tx, isolation string, limit int)`; `ClusterLabRunner.MaxNamespaceHosted int` (0 → `DefaultMaxNamespaceHosted = 8`).
- `Capacity.HostedRunning/HostedMax` stay for vCluster; add `NamespaceRunning`, `NamespaceMax` (json `namespace_running`, `namespace_max`).

- [ ] Tests first (Postgres testcontainers as the existing hosted tests): namespace lab defaults and above-default per kind; a namespace lab start refused when 8 namespace labs hold slots while vCluster slots are free (copy from spec §1.3), and the reverse; approval re-check per kind; race for the last namespace slot (exactly one wins); bedtime and sweep still count both kinds; Helm fails with `maxNamespaceLabs: 0`; Terraform var passes to the env.
- [ ] Implement; rename the `max` parameter of `hostedSlot` to `limit`.
- [ ] Docs: approvers/admins pages that mention the cap.
- [ ] `go test ./internal/labs ./internal/docs`, `bash deploy/helm/test.sh`, `cd deploy/aws/main && terraform test`, commit.

### Task 3: the namespace-only runner

**Files:** `internal/labs/hosted_objects.go` (or a new `namespace_objects.go`), `internal/labs/hosted.go`, tests, `deploy/helm/crucible/templates/rbac.yaml`, `deploy/helm/test.sh`, `deploy/toolbox/vcluster-values.yaml`, `docs/deploy-architecture.html` (hosted table + RBAC/admission rows).

**Interfaces — Consumes:** Task 1 (`NamespaceOnly`), Task 2 (`ResourcesOf`).
**Produces:** `newNamespaceObjects(id, toolboxImage string, api netip.AddrPort, releases string, res Resources) (namespaceObjects, error)`; `HostedClusterRunner.ProvisionLab` branches on `lab.Cluster.NamespaceOnly()`.

- [ ] Tests first: objects per spec §1 "What runs in lab-<id>" (no installer; SA `lab`; RoleBinding `lab` → ClusterRole `crucible-lab-namespace`; toolbox `serviceAccountName: lab`, token mounted, control label, kubeconfig command writing `/tmp/kubeconfig` mode 600 with server `https://kubernetes.default.svc`, namespace `lab-<id>`, readiness on the file; quota from the namespace defaults); provision order (namespace, quotas, limits, policies, SA, binding, toolbox, then unpack and charts with labNS = `lab-<id>` and no namespace script); vCluster path unchanged (existing tests stay green).
- [ ] Helm: ClusterRole `crucible-lab-namespace` exactly as spec §1; Crucible's SA gets `bind` on it (resourceNames); the binding admission policy admits the `lab` shape and still refuses any other; test.sh asserts the role has no `networkpolicies`/`ingresses` write, no `gateway.networking.k8s.io`/`traefik.io`, and the policy expressions mention `crucible-lab-namespace`.
- [ ] vCluster values: `sync.toHost.ingresses.enabled: false` explicit, with a comment why.
- [ ] `go test ./internal/labs`, `go vet -tags cluster ./internal/labs`, `bash deploy/helm/test.sh`, commit.

### Task 4: usage — reserved, requested, live

**Files:** `internal/labs/usage.go` (new), `internal/labs/service.go` (lab view), `internal/labs/http.go` (`GET /api/labs/hosted`), `deploy/helm/crucible/templates/rbac.yaml` (+ test.sh), tests.

**Produces:**
- `type UsageView struct { Isolation string; Reserved ResourcesView; Requested UsedView; Live *LivePair; Share SharePair }` with JSON exactly as spec §1.4 (`UsedView{CPU, Memory, Pods, Storage string}`, `LivePair{CPU, Memory string}`, `SharePair{CPUPercent, MemoryPercent float64}` → `cpu_percent`, `memory_percent`).
- `func (c *ClusterRunner) Usage(ctx context.Context, ns string, allocatable ResourcePair) (UsageView, error)` — quota `lab-quota` hard/used; metrics via the `metrics.k8s.io/v1beta1` pods list (dynamic or REST client; no new module dependency), any metrics error → `Live: nil`.
- Lab view field `Usage *UsageView json:"usage,omitempty"` for a ready hosted lab; a 10 s per-lab cache; a failed quota read leaves `usage` out and logs.
- `GET /api/labs/hosted` → `[{id, title, user, isolation, reserved{cpu,memory}, requested{cpu,memory}, live|null}]`, permission: may approve hosted labs (as the cluster part of the capacity view).
- RBAC: `get`,`list` on `pods` in group `metrics.k8s.io`.

- [ ] Tests first: Usage from a fake clientset quota (hard + status.used) and a metrics reader stub (present / missing → nil); share percentages; cache returns the same view within 10 s; lab view includes usage only for hosted ready labs; `/api/labs/hosted` refuses a trainee and lists both kinds for an approver; Helm test checks the metrics rule.
- [ ] Implement, commit.

### Task 5: show usage in the UI

**Files:** `web/src/components/ResourcesPanel.tsx`, `web/src/lib/resources.ts`, `web/src/pages/Lab.tsx`, `web/src/pages/Approvals.tsx`, `web/src/types.ts`, tests beside them, `web/src/theme/app.css` if needed, `.claude/skills/crucible-ui/SKILL.md`, `docs/user/trainees/…` and `docs/user/approvers…` pages that describe the Resources panel and the Approvals page.

- [ ] Use the crucible-ui skill. Lab page, ready hosted lab: *What this lab uses* — CPU and memory meters (requested of reserved) with the live figure in words, pods and storage as numbers, one line on its share of Crucible's cluster, "Live use isn't available on this cluster." when `live` is null; kind shown in words (*vCluster* / *Namespace*). Approvals: *Labs on Crucible's cluster* table (lab, who, kind, reserved CPU/memory, in use now) from `/api/labs/hosted`, empty state when none.
- [ ] Pure formatting in `lib/resources.ts` with tests (quantities to words, percent rounding); component tests for both views; one live region per panel.
- [ ] `cd web && npm test && npx tsc -b && npm run build && npm run lint`, `go test ./internal/docs`, commit.

### Task 6: lab web — server side

**Files:** `internal/labs/labweb.go` (new: config, objects, token/cookie, auth handler), `internal/labs/hosted.go` (create web objects after charts; namespace label), `internal/labs/http.go` (routes), `internal/httpapi` (Origin-guard exemption only if needed for the GET — prefer none), `cmd/crucible/serve.go` (env), tests.

**Produces:**
- `type LabWebConfig struct { Domain string /* host, no port */; Port string; Scheme string; AuthURL string; Gateway string /* ns/name */; ProxyNamespace string }`; `func ParseLabWeb(publicURL, domain, authURL, gateway, proxyNS string) (LabWebConfig, error)`; off when domain empty.
- `func (c LabWebConfig) Address(id, name string) string`; `func (c LabWebConfig) parseHost(host string) (id, name string, ok bool)`.
- `func labWebObjects(cfg LabWebConfig, id string, web []content.LabWeb, vcluster bool) (route []*unstructured.Unstructured, mw *unstructured.Unstructured, np *networkingv1.NetworkPolicy)`.
- `type webKeys` with `token(id, name string, user int64, now time.Time) string`, `checkToken`, `cookie`, `checkCookie` (HMAC-SHA256, random key at start).
- Routes: `POST /api/labs/{id}/web/{name}` → `{"url": …}`; `GET /api/lab-web/auth` (outcomes per spec §2.5). Lab view gains `web: [{name, label?}]` for a ready hosted lab when lab web is on.

- [ ] Tests first: address and host parsing (port present/absent, uppercase host, foreign domain, bad label); objects (hostname, ExtensionRef to `lab-web-auth`, backend name per kind, parentRef from config, policy from proxy namespace + `app.kubernetes.io/name: traefik`); token/cookie expiry, wrong host, wrong lab, tampered MAC; auth handler: 404 unknown host/lab/entry/not ready, 302 + `Set-Cookie` attributes for a valid enter, 200 with a valid cookie, 401 without, 401 after the user loses access (permission re-checked), 404 after the lab ends; `POST …/web/{name}` refuses a user who can't see the lab and an unknown name; provisioning a hosted lab with web creates the objects through a fake dynamic client and labels the namespace; without web, none.
- [ ] Implement; commit.

### Task 7: lab web — platform (Helm, Terraform, docs)

**Files:** `deploy/helm/crucible/templates/labweb.yaml` (Gateway), `templates/rbac.yaml` (httproutes, middlewares; admission policy `crucible-lab-web`), `templates/crucible.yaml` (env), `values.yaml`, `deploy/helm/test.sh`, `deploy/aws/main/{variables.tf,main.tf,main.tftest.hcl,terraform.tfvars.example}` + the node's cloud-init template (HelmChartConfig for Traefik), `docs/deploy-architecture.html`, `docs/aws-deploy.html`, `docs/ssm-access.html`, `docs/runbooks/aws.md` if it lists Helm values.

- [ ] Tests first (test.sh / terraform test): with `labWeb.domain` set the chart renders the Gateway (class `traefik`, listener port 8000, hostname `*.<domain>`, allowedRoutes selector `crucible.io/lab-web: "true"`) and the four env vars; without it, neither; RBAC has create/get/delete on `httproutes` and `middlewares.traefik.io`; the admission policy refuses non-Crucible creators of HTTPRoute/Middleware/Ingress in `lab-*` and HTTPRoute hostnames outside `-<id>.<domain>` (expression text assertions, plus the kind test in Task 9 for behaviour); Terraform writes the HelmChartConfig (`providers.kubernetesGateway.enabled: true`, `gateway.enabled: false`) when lab web is on and passes the domain.
- [ ] Docs: how a lab UI is reached (ssm-access, aws-deploy step and check), the Gateway and policy in deploy-architecture.
- [ ] Commit.

### Task 8: lab web — UI

**Files:** `web/src/pages/Lab.tsx`, `web/src/lib/` (a small pure helper if logic is needed), tests, `.claude/skills/crucible-ui/SKILL.md`, `docs/user/trainees/…` (cluster labs page).

- [ ] Use the crucible-ui skill. For each `lab.web` entry an *Open <name>* control in the lab toolbar: calls `POST /api/labs/{id}/web/{name}`, then opens the returned URL in a new tab (open the tab synchronously on click and set its location after the call, so popup blockers allow it); errors via the existing alert pattern. Tests for the call and the error path.
- [ ] Trainee doc: opening a lab's web app, that it opens in its own tab and only for them; troubleshooting (tunnel not running).
- [ ] `cd web && npm test && npx tsc -b && npm run build && npm run lint`, `go test ./internal/docs`, commit.

### Task 9: kind and browser proof

**Files:** `scripts/cluster-check.sh`, `deploy/compose/cluster.yml`, `internal/labs/namespace_integration_test.go` (build tag `cluster`), example content (a namespace lab with a web entry — prefer a new module in a seeded training whose e2e specs don't count modules, else a new small training registered in `examples/platform`), `e2e/tests/hosted-lab.spec.ts`, `docs/test-guide.html` (phase for namespace labs and lab web).

- [ ] cluster-check: install Traefik chart 34.2.0 with image `traefik:v3.3.6` (`providers.kubernetesGateway.enabled=true`, `gateway.enabled=false`, Service ClusterIP) and metrics-server (pinned chart, `--kubelet-insecure-tls`), pre-load their images; apply the chart's Gateway (render with `labWeb.domain`); a Service `crucible` + EndpointSlice in namespace `crucible` pointing at the compose api container's kind-network IP (so the Middleware's auth URL has the production shape); port-forward Traefik to `localhost:18081` for the browser stage; compose `cluster.yml` turns on hosted labs and lab web (`CRUCIBLE_LAB_WEB_DOMAIN=lab.localhost:18081`).
- [ ] Kind Go test `TestNamespaceLabOnKind` (as Crucible's SA): provision a namespace lab with a web entry; assert every Review Focus 1 refusal as the `lab` SA, cross-namespace read refused, quota and baseline Pod Security hold, `Usage` reads reserved/requested and live (metrics may take ~60 s to appear: poll); through Traefik (port-forward from the test) the 401 → enter 302 → 200 flow, another lab's cookie 401, after destroy 404; admission refuses an HTTPRoute with another lab's hostname as the admin. The auth endpoint in this test is the real handler served on the host and reached from Traefik as in production shape.
- [ ] Browser spec (cluster project): a trainee picks Crucible's cluster for the namespace lab, sees *What this lab uses*, opens the web entry and sees the app's page.
- [ ] Run `KEEP=1 KEYCLOAK_PORT=8082 make cluster-check` until "🔥 Cluster check passed." (iterate per spec against the kept stack, one full run at the end), then delete `crucible-m4` and images you built, and restore the local stack (`go run ./cmd/crucible local up --keycloak-port 8082 && docker restart crucible-local-api-1`). Commit.
