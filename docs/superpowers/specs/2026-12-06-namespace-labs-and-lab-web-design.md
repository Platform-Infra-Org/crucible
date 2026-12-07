# Namespace-only hosted labs and lab web UIs

Status: approved by the owner's goal (2026-12-06). Builds on the hosted cluster labs spec
(`docs/superpowers/specs/2026-12-01-hosted-cluster-labs-design.md`, "the hosted spec"); everything there holds unless
this spec says otherwise.

Two features:

1. **Namespace-only hosted labs.** A cluster lab may run on Crucible's cluster straight in its `lab-<id>` namespace,
   without a vCluster: faster to start, smaller, and still fenced. Its size is reserved and checked against the
   cluster like every hosted lab, and what it reserves and uses is shown to the trainee and to approvers.
2. **Lab web UIs.** A hosted lab may declare web apps (Argo CD's UI, Grafana, a sample app). Crucible gives each one an
   address on its own origin, reached through the same `crucible aws connect` tunnel, routed by the Gateway API and
   guarded by a forwardAuth check against Crucible.

## 1. Namespace-only hosted labs

### Choosing it

`lab.yaml` gains `cluster.isolation`:

```yaml
cluster:
  isolation: namespace   # or vcluster (the default)
```

- `vcluster` (default, today's behaviour): a vCluster in `lab-<id>`; the trainee is cluster-admin inside it.
- `namespace`: the charts install straight into `lab-<id>` on Crucible's cluster; the trainee has rights in that
  namespace only. Lint refuses `isolation: namespace` with `cluster_wide: true` ("a namespace-only lab can't create
  cluster-wide resources: drop cluster_wide or use isolation: vcluster").
- It applies only when the lab runs on Crucible's cluster. On the trainee's own cluster (the agent) nothing changes.
- The default stays `vcluster` so no existing lab changes behaviour (a lab may ask the trainee to create namespaces or
  read nodes, which namespace-only refuses). Authors opt in.

### What runs in `lab-<id>`

The same fence as a hosted vCluster lab (hosted spec §1): the namespace with Pod Security `baseline` enforced,
`lab-quota` (sized from §1.3 below), `lab-reserved-priorities`, `lab-limits`, `lab-default-deny`, `lab-control-api`.
Instead of the installer pod and the vCluster:

- **ServiceAccount `lab`** and **RoleBinding `lab`** to the ClusterRole **`crucible-lab-namespace`** (Helm chart). The
  RoleBinding is the only binding Crucible may make to that role; the admission policy that today admits only the
  `vcluster-installer` binding admits this shape too (subject: ServiceAccount `lab` in the same namespace; role:
  `crucible-lab-namespace`), nothing else.
- **ClusterRole `crucible-lab-namespace`**, bound only per namespace, so it never reaches outside `lab-<id>`:
  - core: `pods`, `pods/log`, `pods/exec`, `pods/attach`, `pods/portforward`, `services`, `configmaps`, `secrets`,
    `persistentvolumeclaims`, `serviceaccounts`: all verbs; `endpoints`, `events`, `resourcequotas`, `limitranges`: read
    (hand-written endpoints behind a selectorless Service would let a lab steer the web proxy anywhere, §2.3).
  - `apps` (deployments, statefulsets, replicasets, daemonsets and their `/scale`), `batch` (jobs, cronjobs),
    `autoscaling` (horizontalpodautoscalers), `policy` (poddisruptionbudgets), `coordination.k8s.io` (leases): all verbs.
  - `rbac.authorization.k8s.io` roles and rolebindings: all verbs (Kubernetes' escalation check still applies: nobody
    grants what they don't hold).
  - `networking.k8s.io` networkpolicies and ingresses, `discovery.k8s.io` endpointslices: read only.
  - Nothing in `gateway.networking.k8s.io` or `traefik.io`. A trainee who could add a NetworkPolicy could open their
    pods past `lab-default-deny` (policies add up); one who could add an Ingress or route could claim a hostname.
- **Toolbox pod `lab`**: as the hosted toolbox (non-root, IMDS guard, `LAB_*` env), plus:
  `serviceAccountName: lab` with its token mounted, the `crucible.io/part: control` label (so `lab-control-api` lets it
  reach the API server; only Crucible may set that label), and a start command that writes `/tmp/kubeconfig` (mode
  600) from the token: server `https://kubernetes.default.svc`, the token's CA, namespace `lab-<id>`, context
  `crucible`. Readiness waits for the file, as today.
- **Charts** install from the toolbox, as the `lab` service account, into `lab-<id>` (the same render, check and install
  scripts; the namespace already exists, so no namespace script). `CheckRendered` runs as for any lab that isn't
  `cluster_wide`. A chart that creates something the role doesn't allow fails with Kubernetes' own "forbidden"
  message, which the lab's error shows.
- **Admission, for both kinds** (the trainee here holds pod and service writes): a Service in `lab-*` may not set
  `spec.externalIPs` (policy `crucible-lab-external-ips`: kube-proxy would capture that address for every pod on the
  node, CVE-2020-8554) nor be of `type: ExternalName` (same policy: as a lab web route's backend it would turn Traefik
  into a proxy to any name); nothing in `gateway.networking.k8s.io`, `traefik.io` or `traefik.containo.us`, nor an
  Ingress, may be created or changed in `lab-*` (policy `crucible-lab-routes`, cluster admins included: Traefik reads
  its own IngressRoutes, TCP routes and TLS stores from every namespace, and an IngressRouteTCP on ``HostSNI(`*`)`` would
  take all of port 80), except, with lab web on, the HTTPRoutes, Middlewares and Ingresses `crucible-lab-web` then
  limits to Crucible; the toolbox pod `lab` may be created or changed only by Crucible's service account (Crucible
  runs checks in it, so a trainee's own pod named `lab` would forge results).
- Ending the lab deletes the namespace, as today.

### 1.3 Size, reservation and not overprovisioning

Every hosted lab, either kind, reserves its size through `lab-quota`'s `requests.cpu` and `requests.memory`; every
container gets requests from `lab-limits` when its chart sets none, so nothing in a lab runs unreserved. Crucible
counts every `lab-*` quota when it reads the room (hosted spec §9), so the two kinds share one account of the node.

- **Defaults for `isolation: namespace`**: cpu `250m`, memory `512Mi`, cpu_limit `2`, memory_limit `2Gi`, pods `10`,
  storage `5Gi` (no vCluster to carry; a toolbox and a small app fit). vCluster labs keep 750m / 2Gi / 8 / 8Gi / 40 / 10Gi.
- **Lint floor for namespace labs**: cpu ≥ `100m`, memory ≥ `128Mi`, pods ≥ `2` (the toolbox and one pod).
  vCluster labs keep 250m / 768Mi / 5.
- **Above the default** compares against the default of the lab's own kind; above it, an approver decides (hosted
  spec §9).
- **The ceiling** (`hostedClusterLabs.maxLab`) applies to both kinds.
- **Fit**: a start (and the provision after an approval) is refused when the lab's reservation is more than the cluster
  has free, the same check for both kinds. Reservations are taken one at a time: the provision holds a process-wide
  lock (one replica) from reading the room until its `lab-quota` exists (or it fails before then), so two labs
  starting together never both count the same free room.
- **Caps**: vCluster labs keep `hostedClusterLabs.maxLabs` (default 3: each runs its own API server). Namespace labs get
  their own `hostedClusterLabs.maxNamespaceLabs` (`CRUCIBLE_HOSTED_CLUSTER_MAX_NAMESPACE_LABS`, Terraform
  `hosted_cluster_max_namespace_labs`), default `8`. Both are counted under the same advisory lock as today, each
  against its own kind: `lab_instances` gains `cluster_isolation` (`vcluster`/`namespace`, empty for other labs), set
  when a hosted lab is inserted. The refusal names the kind: "Crucible's cluster is running as many namespace labs as
  it allows (8). Try again when one ends." Helm fails when `maxNamespaceLabs < 1`.
- Limits may add up past the node (as in any cluster); requests never do. When memory runs short the kubelet evicts
  pods using most beyond their requests, lowest priority first: lab pods are priority 0, Crucible's own pods run at
  `crucible-platform` (hosted spec §1).

### 1.4 What a lab uses, shown

`GET /api/labs/{id}` gains `usage` for a hosted lab that is ready (either kind), for anyone who may see the lab page:

```json
"usage": {
  "isolation": "namespace",
  "reserved": {"cpu": "250m", "memory": "512Mi", "cpu_limit": "2", "memory_limit": "2Gi", "pods": "10", "storage": "5Gi"},
  "requested": {"cpu": "150m", "memory": "192Mi", "pods": "3", "storage": "0"},
  "live": {"cpu": "12m", "memory": "141Mi"},
  "share": {"cpu_percent": 6.3, "memory_percent": 3.1}
}
```

- `reserved`: `lab-quota`'s hard values. `requested`: its `status.used` (what the lab's pods have claimed of it).
- `live`: the sum of the lab's pod metrics from `metrics.k8s.io` (k3s ships metrics-server); `null` when the metrics
  API isn't there or fails. A failed read never fails the page.
- `share`: the reservation as a percentage of the cluster's allocatable CPU and memory.
- Read on request, cached 10 s per lab. Crucible's RBAC gains `get`/`list` on `pods.metrics.k8s.io` (read-only,
  cluster-wide, like the quota list it already has).

**Lab page**: the Resources panel (hosted spec §9) on a running hosted lab becomes *What this lab uses*: reserved,
claimed by its pods and in use now, CPU and memory as a meter each (claimed of reserved), pods and storage as numbers,
and one line on its share of Crucible's cluster. Without metrics: "Live use isn't available on this cluster."

**Approvals page**: under the cluster's room, a table *Labs on Crucible's cluster* for those who may approve hosted
labs: lab, who, kind (*vCluster* / *Namespace*), reserved CPU and memory, in use now. `GET /api/labs/hosted` returns
it (same permission as approving a hosted lab).

## 2. Lab web UIs

### 2.1 Declaring one

```yaml
cluster:
  web:
    - { name: argocd, service: argocd-server, port: 80 }
```

- At most 3 entries. `name`: a DNS label of at most 15 characters, unique in the lab. `service`: a DNS-1035 label (the
  Service the lab's charts create in `lab-<id>`, as the author named it). `port`: the Service port, 1–65535.
- Offered only when the lab runs on Crucible's cluster and the server has lab web turned on (§2.4). On the trainee's
  own cluster nothing is shown (they have `kubectl port-forward`).

### 2.2 The address

`<scheme>://<name>-<id>.<domain>[:<port>]/`, where the scheme comes from `CRUCIBLE_PUBLIC_URL`, `<domain>` from
`CRUCIBLE_LAB_WEB_DOMAIN`, and the port from that variable when it carries one (`lab.localhost:18081`, the local stack,
where Traefik on kind is a port-forward of its own) and otherwise from `CRUCIBLE_PUBLIC_URL`. Host matching ignores the
port. On an `--access ssm` install: `http://argocd-ab12cd34ef56.lab.localhost:18080/`. Browsers
resolve `*.localhost` to the loopback address, so the one `crucible aws connect` tunnel carries it; nothing changes in
`connect`. Each UI is its own origin: the lab's JavaScript never runs on Crucible's origin, and Crucible's session
cookie (host-only, no `Domain`) is never sent to it.

### 2.3 Routing: Gateway API, with Traefik's forwardAuth

**Choice: Gateway API**, over Ingress + forwardAuth:

| | Gateway API (chosen) | Ingress + forwardAuth |
|---|---|---|
| On our k3s | `v1.34.1+k3s1` ships Traefik 3.3.6 and the Gateway API v1.2.1 CRDs; one `HelmChartConfig` turns Traefik's Gateway provider on | works as shipped |
| Who may attach a route | the Gateway's `allowedRoutes` admits only namespaces labelled `crucible.io/lab-web: "true"` | any namespace that can create an Ingress |
| Auth | HTTPRoute `ExtensionRef` filter to a Traefik `Middleware` (forwardAuth) in the route's namespace | annotation to a Middleware |
| Direction | the maintained Kubernetes routing API | frozen API |

Both need Traefik's Middleware for the auth hop (Gateway API's own external-auth filter is still experimental), and
both need an admission policy on hostnames; the Gateway adds a structural guard on which namespaces may attach and
keeps platform routing (the Gateway, owned by Crucible's chart) apart from per-lab routes (owned by Crucible's server).

**Objects:**

- **Platform (Helm chart)**: a `Gateway` `crucible-labs` in Crucible's namespace, `gatewayClassName: traefik`, one
  listener `labs` (protocol HTTP, port `8000`, Traefik's `web` entrypoint, hostname `*.<domain>`, `allowedRoutes`
  from namespaces with the label `crucible.io/lab-web: "true"`). k3s: a `HelmChartConfig` for `traefik` in
  `kube-system` sets `providers.kubernetesGateway.enabled: true` and `gateway.enabled: false` (no default Gateway),
  written by the AWS node's cloud-init.
- **Per lab with web entries (server)**, created after its charts are installed:
  - the namespace label `crucible.io/lab-web: "true"` (set when the namespace is created);
  - `Middleware` `lab-web-auth` (`traefik.io/v1alpha1`): `forwardAuth.address` = `CRUCIBLE_LAB_WEB_AUTH_URL`;
  - per entry an `HTTPRoute` `web-<name>`: `parentRefs` the Gateway, `hostnames: [<name>-<id>.<domain>]`, one rule with
    the `ExtensionRef` filter to `lab-web-auth` and a `backendRef` to the Service: as named in a namespace lab;
    `<service>-x-lab-<id>-x-vc` in a vCluster lab (the name vCluster gives the synced Service);
  - `NetworkPolicy` `lab-web`: ingress to the lab's pods from the proxy's pods (`CRUCIBLE_LAB_WEB_PROXY_NAMESPACE`,
    default `kube-system`, pods labelled `app.kubernetes.io/name: traefik`).
  All go with the namespace.
- **RBAC**: Crucible's service account may create, get and delete `httproutes` and `middlewares.traefik.io` in `lab-*`
  (the `crucible-labs-only` admission policy already confines it to `lab-*`).
- **Admission** (new policy `crucible-lab-web`): in `lab-*`, an `HTTPRoute` or Traefik `Middleware` (and any
  `Ingress`) may be created or changed only by Crucible's service account; in a namespace labelled
  `crucible.io/lab-web`, `Endpoints` and `EndpointSlices` only by Kubernetes' endpoint, endpointslice and
  endpointslice-mirroring controllers (so a lab can't point its route's Service at another lab or at Crucible); an `HTTPRoute`'s hostnames must each end in
  `-<id>.<domain>` for its own namespace `lab-<id>`, and its parentRef must be the Crucible Gateway. The vCluster
  values pin `sync.toHost.ingresses.enabled: false` (the chart's default today) so a vCluster never puts an Ingress on
  the host.

### 2.4 Configuration

| Env (Helm value) | Meaning |
|---|---|
| `CRUCIBLE_LAB_WEB_DOMAIN` (`labWeb.domain`) | the parent domain, e.g. `lab.localhost`; empty turns lab web off |
| `CRUCIBLE_LAB_WEB_AUTH_URL` (derived) | where Traefik sends the auth check: `http://crucible.<ns>.svc.cluster.local:<port>/api/lab-web/auth` |
| `CRUCIBLE_LAB_WEB_GATEWAY` (derived) | `<ns>/crucible-labs` |
| `CRUCIBLE_LAB_WEB_PROXY_NAMESPACE` (`labWeb.proxyNamespace`) | where the proxy's pods run, default `kube-system` |

Terraform: `lab_web` (default true with `--access ssm`, domain `lab.localhost`; off for a public install until wildcard
DNS and a wildcard certificate exist, which this spec leaves out).

### 2.5 Signing in to a lab's UI

1. The lab page shows *Open Argo CD* (`<name>`) beside the terminal for a ready hosted lab. It calls
   `POST /api/labs/{id}/web/{name}` (same-origin, the caller may see the lab page), which returns
   `{"url": "<address>/_crucible/enter?t=<token>"}`, and opens it in a new tab.
2. The token is an HMAC-SHA256 over lab id, web name, user id, an expiry 60 s out and a random nonce, keyed by a random
   key the server makes at start (one replica; a restart only means clicking *Open* again). It is single-use: once the
   enter path accepts it, the same token is refused (an in-memory set of spent tokens, each dropped once it has
   expired). Until then it is a bearer link: whoever opens it first gets in as its user.
3. Traefik calls the auth URL for every request to the UI with `X-Forwarded-Host`, `X-Forwarded-Uri`,
   `X-Forwarded-Method` and the browser's cookies. `GET /api/lab-web/auth`:
   - host not `<name>-<id>.<domain>`, no such lab, not ready, or no such web entry: `404`;
   - path `/_crucible/enter` with a valid token for this host whose user may still see the lab: `302` to `/` with
     `Set-Cookie: crucible_lab_web=<value>` (host-only, `Path=/`, `HttpOnly`, `SameSite=Lax`, `Secure` on https,
     max age 8 h), the value an HMAC over lab id, web name, user id and expiry;
   - a valid `crucible_lab_web` cookie for this host whose user may still see the lab: `200` (Traefik passes the
     request on);
   - otherwise `401` with a short page: "Open this from your lab's page in Crucible."
   "May still see the lab" is the lab page's own check, re-run on every request, so ending the lab or losing access
   closes the UI at once.
4. The auth endpoint is a plain GET and changes nothing in Crucible, so it is outside the Origin guard. Spoofed
   `X-Forwarded-*` headers gain nothing: the answer depends on a token or cookie for that exact host.

## 3. Tests

- **Unit**: lint (isolation, web entries, per-kind floors and defaults); per-kind defaults, above-default and caps
  (including the cap race under the lock); namespace objects (role binding shape, toolbox SA/kubeconfig/control label,
  no installer); usage view from a quota and metrics (metrics absent → `live: null`); web objects (route hostnames,
  vCluster backend name, middleware, network policy, namespace label); token and cookie (expiry, wrong host, wrong
  lab, tampered, single use); auth handler outcomes (404/302/200/401, revoked access); Helm (`maxNamespaceLabs < 1` fails, Gateway
  rendered only with a domain, RBAC and admission); Terraform (HelmChartConfig written with lab web on).
- **Kind** (`make cluster-check`, build tag `cluster`): Traefik chart 34.2.0 / image 3.3.6 with the Gateway provider and
  metrics-server installed; the chart's Gateway reaches `Programmed`; Crucible's Service is a selectorless Service whose
  EndpointSlice points at the Crucible under test, so Traefik asks the production auth URL; the chart's host-less
  Ingress is there too. `TestNamespaceLabOnKind`: a namespace-only lab with a web entry provisions as Crucible's
  service account; the trainee (as the `lab` service account) can deploy and exec in `lab-<id>` but is refused creating
  a NetworkPolicy, an Ingress, an HTTPRoute, a Middleware, an EndpointSlice, a namespace, a RoleBinding to a stronger
  role, changing the quota or limits, and reading another namespace or nodes; quota, reserved priorities and baseline
  Pod Security hold; every new admission policy refuses what it should (binding shapes, `crucible-lab-toolbox`:
  `kubectl run lab`, an image patch and an ephemeral container, even as cluster-admin; `crucible-lab-external-ips`; `crucible-lab-routes` (a Gateway, an IngressRoute, an
  IngressRouteTCP and a TLSStore as cluster-admin);
  `crucible-lab-web` against cluster-admin; `crucible-lab-web-route` against Crucible itself for another lab's
  hostname, a deeper name, no hostname or another parent; `crucible-lab-web-endpoints` against cluster-admin, while the
  controllers still give the chart's Service its endpoints); usage reads reserved, requested and live. The route is
  `Accepted` with `ResolvedRefs` (its Middleware found), and Traefik may not update or patch HTTPRoutes (it writes
  only their status). Through Traefik: no cookie → 401; the enter link → 302 to the absolute address and a cookie;
  then 200 with the app's page; another lab's cookie → 401; another host still reaches Crucible's Ingress while the
  lab's host stays the lab's; after the lab ends → 404 at once, and once its namespace (and route) is gone the name
  falls through to Crucible's host-less Ingress like any unknown name, never the lab's page. `TestHostedClusterLabOnKind` gives its vCluster lab a web
  entry: the synced Service gets its endpoints from the controllers under the endpoints guard, the route resolves, the
  syncer is never refused, a selectorless Service's hand-written endpoints never reach the host, and an ExternalName
  Service made inside the vCluster is refused there with the host policy's message (the syncer creates the host copy
  before the vCluster answers).
- **Browser** (cluster project): a trainee runs a namespace lab on Crucible's cluster, sees *What this lab uses*, opens
  its web UI from the lab page and sees the app's page.

## Decisions

| Topic | Decision |
|---|---|
| Opt-in | `cluster.isolation: namespace`; default `vcluster`, so no lab changes behaviour |
| Trainee rights | a namespace-bound ClusterRole without network policies, ingresses, routes or quotas |
| Size | namespace defaults 250m / 512Mi / 2 / 2Gi / 10 pods / 5Gi; same reservation, fit and ceiling rules as vCluster labs |
| Caps | per kind: vCluster 3, namespace 8, one lock |
| Visibility | reserved, requested, live and cluster share on the lab page; a table of hosted labs for approvers |
| Routing | Gateway API on Traefik with an ExtensionRef forwardAuth Middleware; one Gateway, a route per web entry |
| Origin | one subdomain per web entry under `CRUCIBLE_LAB_WEB_DOMAIN`, same tunnel |
| Auth | 60 s single-use token → host-only cookie, every request re-checked against the lab page's permission |
| Out of scope | public installs (wildcard DNS and certificate), UIs on the trainee's own cluster, autoscaling nodes, more API replicas |
