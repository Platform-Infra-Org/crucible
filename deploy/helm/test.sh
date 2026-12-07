#!/usr/bin/env bash
# helm lint + assertions on rendered manifests (no cluster needed).
set -euo pipefail
chart="$(dirname "$0")/crucible"
helm lint "$chart" --set backup.bucket=b --set backup.region=eu-west-1 --set oidc.issuer=https://sso
out=$(helm template t "$chart" --set backup.bucket=b --set backup.region=eu-west-1 --set oidc.issuer=https://sso --set host=crucible.example.com)
need() { grep -q -- "$1" <<<"$out" || { echo "missing: $1"; exit 1; }; }
need 'kind: CronJob'
need 'pg_dump -h postgres -U crucible -Fc crucible'
need "to_regclass('public.users')"                       # restore only into an empty database
need 'router.tls.certresolver: le'
need 'router.entrypoints: websecure'
need 'host: crucible.example.com'
need 'imagePullPolicy: IfNotPresent'
need 'image: "docker.io/library/crucible:dev"'
if grep -q imagePullSecrets <<<"$out"; then echo "default render must have no imagePullSecrets"; exit 1; fi
need 'type: Recreate'
need 'CRUCIBLE_QUIZ_SECRET'
need 'list-objects-v2'
need 'max_by(Contents || `\[\]`, &Key).Key'
need -- '--single-transaction'
need 'inited=$(psql'
need 's3://b/latest/crucible-latest.dump'                 # backup keeps a never-expiring copy
need 'head-object --bucket "b" --key latest/crucible-latest.dump'
need 'latest=latest/crucible-latest.dump'
need 'cat /tmp/head.err >&2; exit 1'                      # other S3 errors fail loudly
# Cluster labs (M4): least-privilege RBAC, confined by an admission policy to lab namespaces.
need 'serviceAccountName: crucible'
need 'kind: ClusterRole'
need 'pods/exec'
need 'kind: ValidatingAdmissionPolicy'
need "system:serviceaccount:default:crucible"
need 'pod-security.kubernetes.io/enforce'
need 'name: CRUCIBLE_LAB_CLUSTER'
need 'requests: { cpu: 500m, memory: 1Gi }, limits: { cpu: 500m, memory: 1Gi }'   # postgres: Guaranteed QoS
need 'requests: { cpu: 250m, memory: 512Mi }, limits: { cpu: 250m, memory: 512Mi }'  # api: Guaranteed QoS
base="--set backup.bucket=b --set backup.region=eu-west-1 --set oidc.issuer=https://sso"
# access = ssm: plain HTTP on Traefik's web entrypoint, any Host (through the tunnel it is localhost:<port>).
plain=$(helm template t "$chart" $base --set tls.enabled=false --set host= --set publicURL=http://localhost:18080)
ing=$(sed -n '/^kind: Ingress$/,/^---$/p' <<<"$plain")
grep -q 'router.entrypoints: web$' <<<"$ing" || { echo "tls off: the Ingress must use the web entrypoint"; exit 1; }
if grep -qE 'router.tls|certresolver|^ *host:' <<<"$ing"; then echo "tls off: no TLS, no cert resolver, no host rule"; exit 1; fi
grep -q 'CRUCIBLE_PUBLIC_URL, value: "http://localhost:18080"' <<<"$plain" || { echo "tls off: the API's public URL is the localhost one"; exit 1; }
if helm template t "$chart" $base --set tls.enabled=false >/dev/null 2>&1; then echo "tls off with an https publicURL must fail"; exit 1; fi
if helm template t "$chart" $base --set publicURL=http://localhost:18080 >/dev/null 2>&1; then echo "an http publicURL with tls on must fail"; exit 1; fi
if grep -q CRUCIBLE_BOOTSTRAP_ADMIN <<<"$out"; then echo "bootstrap admin is opt-in"; exit 1; fi
boot=$(helm template t "$chart" $base --set bootstrapAdmin=boss@example.com)
grep -q 'name: CRUCIBLE_BOOTSTRAP_ADMIN, value: "boss@example.com"' <<<"$boot" || { echo "missing: bootstrap admin env"; exit 1; }
if grep -q CRUCIBLE_PLATFORM <<<"$out"; then echo "configuration lives in Postgres: no platform repo"; exit 1; fi
if grep -q CRUCIBLE_PREVIEW <<<"$out"; then echo "preview mode must never be rendered by the chart"; exit 1; fi
if grep -q CRUCIBLE_CLUSTER_PRIVILEGED <<<"$out"; then echo "privileged lab pods must be opt-in"; exit 1; fi
rbac=$(helm template t "$chart" $base --show-only templates/rbac.yaml)
if grep -qE 'secrets|"\*"|- \*$|\[\*\]' <<<"$rbac"; then echo "crucible-labs must not touch secrets or use wildcards"; exit 1; fi
if grep -qE 'rolebindings|clusterroles|escalate|bind|impersonate' <<<"$rbac"; then echo "crucible-labs must not manage RBAC"; exit 1; fi
if helm template t "$chart" $base --set clusterLabs.unsafePrivileged=true >/dev/null 2>&1; then echo "unsafePrivileged must require explicit acknowledgement"; exit 1; fi
dev=$(helm template t "$chart" $base --set clusterLabs.unsafePrivileged=true --set clusterLabs.iUnderstandPrivilegedLabsAreUnsafe=true)
grep -q 'name: CRUCIBLE_CLUSTER_PRIVILEGED' <<<"$dev" || { echo "missing: dev privileged env"; exit 1; }
if grep -q 'pod-security.kubernetes.io/enforce' <<<"$dev"; then echo "dev policy must allow privileged lab pods"; exit 1; fi
off=$(helm template t "$chart" $base --set clusterLabs.enabled=false)
if grep -qE 'kind: ClusterRole|CRUCIBLE_LAB_CLUSTER' <<<"$off"; then echo "clusterLabs.enabled=false must not grant cluster access"; exit 1; fi
if grep -q CRUCIBLE_TOOLBOX_IMAGE <<<"$out"; then echo "cluster labs on trainees' clusters are opt-in (toolboxImage)"; exit 1; fi
tb=$(helm template t "$chart" $base --set toolboxImage=x@sha256:y)
grep -q 'name: CRUCIBLE_TOOLBOX_IMAGE' <<<"$tb" || { echo "missing: toolbox image env"; exit 1; }
grep -q 'automountServiceAccountToken: false' <<<"$off" || { echo "no API token without cluster labs"; exit 1; }
# The node's metadata hop limit is 1 (spec 2026-12-01 section 10): only pods on the host network reach the node role.
# Those are the API (and its restore init container) and the backup job; no other pod may join them.
for t in crucible backup; do
  s=$(helm template t "$chart" $base --show-only "templates/$t.yaml")
  grep -q 'hostNetwork: true' <<<"$s" || { echo "$t: needs hostNetwork for the node role (hop limit 1)"; exit 1; }
  grep -q 'dnsPolicy: ClusterFirstWithHostNet' <<<"$s" || { echo "$t: hostNetwork needs dnsPolicy ClusterFirstWithHostNet"; exit 1; }
done
all=$(helm template t "$chart" $base --set awsLabs.enabled=true --set awsLabs.dryRun=true --set-string labs.sleepSchedule="0 19 * * 0-4" \
  --set hostedClusterLabs.enabled=true --set toolboxImage=x@sha256:y)
[ "$(grep -c 'hostNetwork:' <<<"$all")" = 2 ] || { echo "only the API and the backup job may use hostNetwork"; exit 1; }
# Crucible's own pods schedule ahead of labs (spec 2026-12-01, Decisions: cluster capacity); nothing else uses the class.
pc=$(helm template t "$chart" $base --show-only templates/priorityclass.yaml)
for want in 'kind: PriorityClass' 'name: crucible-platform' 'value: 1000000' 'globalDefault: false' 'description: "Crucible itself: schedules ahead of labs"'; do
  grep -q -- "$want" <<<"$pc" || { echo "priority class: missing $want"; exit 1; }
done
for t in crucible postgres backup; do
  grep -q 'priorityClassName: crucible-platform' <<<"$(helm template t "$chart" $base --show-only "templates/$t.yaml")" ||
    { echo "$t: must run at priority crucible-platform"; exit 1; }
done
[ "$(grep -c 'priorityClassName:' <<<"$all")" = 3 ] || { echo "only the API, Postgres and the backup job run at crucible-platform"; exit 1; }
need 'CRUCIBLE_BLOB_BUCKET, value: "b"'                    # uploads go to the data bucket, not the emptyDir
need 'CRUCIBLE_BLOB_REGION, value: "eu-west-1"'
# AWS labs (M6): off by default; when on, Crucible may write the credentials secret but never read any secret.
if grep -q 'CRUCIBLE_AWS_LABS' <<<"$out"; then echo "aws labs must be opt-in"; exit 1; fi
aws="$base --set awsLabs.enabled=true --set awsLabs.labRoleArn=arn:aws:iam::1:role/l --set awsLabs.opsRoleArn=arn:aws:iam::1:role/o --set awsLabs.stateBucket=sb"
aws="$aws --set awsLabs.planRoleArn=arn:aws:iam::1:role/p --set awsLabs.exportBucket=eb --set awsLabs.exportName=crucible-labs"
awsout=$(helm template t "$chart" $aws)
for want in 'name: CRUCIBLE_AWS_LABS, value: "1"' 'name: CRUCIBLE_AWS_LAB_ROLE_ARN' 'name: CRUCIBLE_AWS_STATE_BUCKET' 'name: AWS_REGION' \
  'name: CRUCIBLE_AWS_PLAN_ROLE_ARN, value: "arn:aws:iam::1:role/p"' 'name: CRUCIBLE_AWS_EXPORT_BUCKET, value: "eb"' \
  'name: CRUCIBLE_AWS_EXPORT_PREFIX, value: "cur"' 'name: CRUCIBLE_AWS_EXPORT_NAME, value: "crucible-labs"'; do
  grep -q -- "$want" <<<"$awsout" || { echo "missing with aws labs: $want"; exit 1; }
done
awsrbac=$(helm template t "$chart" $aws --show-only templates/rbac.yaml)
grep -q 'resources: \[persistentvolumeclaims\]' <<<"$awsrbac" || { echo "aws labs: the workspace volume may be created"; exit 1; }
grep -q 'operations: \[CREATE\], resources: \[persistentvolumeclaims\]' <<<"$awsrbac" || { echo "aws labs: admission confines the workspace volume to lab namespaces"; exit 1; }
if grep -q persistentvolumeclaims <<<"$rbac"; then echo "without aws labs, no volumes"; exit 1; fi
grep -q 'name: CRUCIBLE_AWS_LAB_SUBNET_IDS, value: ""' <<<"$awsout" || { echo "aws labs: an unset lab network is empty"; exit 1; }
net=$(helm template t "$chart" $aws --set awsLabs.vpcId=vpc-0abc --set awsLabs.subnetIds=subnet-01\\,subnet-02)
grep -q 'name: CRUCIBLE_AWS_LAB_VPC_ID, value: "vpc-0abc"' <<<"$net" || { echo "missing: lab VPC env"; exit 1; }
grep -q 'name: CRUCIBLE_AWS_LAB_SUBNET_IDS, value: "subnet-01,subnet-02"' <<<"$net" || { echo "missing: lab subnets env"; exit 1; }
os=$(helm template t "$chart" $aws --set awsLabs.instanceProfile=crucible-lab-instance --set awsLabs.subnetCidrs=10.2.129.0/24)
for want in 'name: CRUCIBLE_AWS_LAB_INSTANCE_PROFILE, value: "crucible-lab-instance"' 'name: CRUCIBLE_AWS_LAB_SUBNET_CIDRS, value: "10.2.129.0/24"' 'fieldPath: status.hostIP'; do
  grep -q -- "$want" <<<"$os" || { echo "missing: $want"; exit 1; }
done
# fixwave I1: the runner pod holds the lab credentials, so its images are pinned by digest, never a re-pushable tag.
for img in CRUCIBLE_AWS_WORKSPACE_IMAGE CRUCIBLE_TERRAFORM_IMAGE; do
  grep -q "name: $img, value: \"[^\"]*@sha256:[0-9a-f]\{64\}\"" <<<"$awsout" || { echo "$img must be pinned by digest"; exit 1; }
done
grep -q 'name: CRUCIBLE_NODE_STORAGE, value: /node-storage' <<<"$awsout" || { echo "aws labs: the free-disk guard"; exit 1; }
grep -q 'mountPath: /node-storage, readOnly: true' <<<"$awsout" || { echo "aws labs: the node storage is read-only"; exit 1; }
grep -q 'hostPath: { path: /var/lib/rancher/k3s/storage/.crucible-free, type: DirectoryOrCreate }' <<<"$awsout" || { echo "aws labs: the free-disk guard mounts an empty directory, never the workspaces"; exit 1; }
if grep -q node-storage <<<"$out"; then echo "no node storage without aws labs"; exit 1; fi
if grep -q crucible-bedtime <<<"$awsout"; then echo "no bedtime without a schedule"; exit 1; fi
bed=$(helm template t "$chart" $aws --set-string labs.sleepSchedule="0 19 * * 0-4")
for want in 'name: crucible-bedtime' 'schedule: "0 19 \* \* 0-4"' 'timeZone: "Europe/Bucharest"' 'command: \["crucible", "labs", "bedtime"\]'; do
  grep -q -- "$want" <<<"$bed" || { echo "missing in the bedtime CronJob: $want"; exit 1; }
done
if grep -E '^ *(workspaceImage|terraformImage):' "$chart/values.yaml" | grep -vq '@sha256:'; then echo "lab/runner image defaults must be digest-pinned"; exit 1; fi
if grep -q CRUCIBLE_GIT_ALLOW_FILE <<<"$out$boot$awsout"; then echo "file git transport must never be rendered"; exit 1; fi
# Real labs: no estimate without the plan role. The billing export is optional (an SCP may deny it): without it, billed
# spend is off; a bucket needs its export name.
if helm template t "$chart" $(sed "s/--set awsLabs.planRoleArn=[^ ]*//" <<<"$aws") >/dev/null 2>&1; then echo "aws labs need awsLabs.planRoleArn"; exit 1; fi
if helm template t "$chart" $(sed "s/--set awsLabs.exportName=[^ ]*//" <<<"$aws") >/dev/null 2>&1; then echo "an export bucket needs awsLabs.exportName"; exit 1; fi
noexp=$(helm template t "$chart" $(sed "s/--set awsLabs.exportBucket=[^ ]*//; s/--set awsLabs.exportName=[^ ]*//" <<<"$aws")) || { echo "aws labs must render without a billing export"; exit 1; }
grep -q -- 'name: CRUCIBLE_AWS_EXPORT_BUCKET, value: ""' <<<"$noexp" || { echo "no export: CRUCIBLE_AWS_EXPORT_BUCKET is empty"; exit 1; }
spend=$(helm template t "$chart" $aws --set awsLabs.spendSource=budget --set awsLabs.budgetName=crucible-labs-monthly)
for want in 'name: CRUCIBLE_AWS_SPEND_SOURCE, value: "budget"' 'name: CRUCIBLE_AWS_BUDGET_NAME, value: "crucible-labs-monthly"'; do
  grep -q -- "$want" <<<"$spend" || { echo "missing: $want"; exit 1; }
done
dry=$(helm template t "$chart" $base --set awsLabs.enabled=true --set awsLabs.dryRun=true)
grep -q -- 'name: CRUCIBLE_AWS_LABS, value: "dryrun"' <<<"$dry" || { echo "missing in dry run: CRUCIBLE_AWS_LABS=dryrun"; exit 1; }
awsrbac=$(helm template t "$chart" $aws --show-only templates/rbac.yaml)
docof() { sed -n "/^kind: $1\$/,/^---\$/p" <<<"$awsrbac"; }
cr=$(docof ClusterRole)
grep -A1 '^    resources: \[secrets\]' <<<"$cr" | grep -q 'verbs: \[create, update\]' || { echo "secrets: create and update only"; exit 1; }
if grep -A1 'secrets' <<<"$cr" | grep -qE '\b(get|list|watch)\b'; then echo "crucible must never read secrets cluster-wide"; exit 1; fi
if grep -q 'pods/log' <<<"$cr"; then echo "pods/log only in crucible-estimates, never cluster-wide"; exit 1; fi
if grep -qE '"\*"|- \*$|\[\*\]|rolebindings|clusterroles|escalate|impersonate' <<<"$awsrbac"; then echo "aws labs: no wildcards, no RBAC management"; exit 1; fi
grep -q 'operations: \[CREATE, UPDATE\], resources: \[secrets\]' <<<"$awsrbac" || { echo "the admission policy must confine secret writes to lab namespaces"; exit 1; }
grep -q 'operations: \[DELETE\], resources: \[pods, secrets, configmaps\]' <<<"$awsrbac" || { echo "the admission policy must confine deletes to lab namespaces and crucible-estimates"; exit 1; }
# Estimates (internal/labs aws.go Plan): plan pods run in crucible-estimates, which Helm creates labelled like the Go
# code's estimatesObjects (crucible.io/lab=estimates, Pod Security baseline); a namespaced Role grants what a plan
# run needs there and nowhere else, and the admission policy allows exactly that namespace besides lab-*.
ns=$(docof Namespace)
for want in 'name: crucible-estimates' 'crucible.io/lab: estimates' 'pod-security.kubernetes.io/enforce: baseline'; do
  grep -q -- "$want" <<<"$ns" || { echo "estimates namespace: missing $want"; exit 1; }
done
role=$(docof Role)
for want in 'namespace: crucible-estimates' 'resources: \[pods/log\]' 'resources: \[networkpolicies\]'; do
  grep -q -- "$want" <<<"$role" || { echo "estimates Role: missing $want"; exit 1; }
done
# least privilege: what aws.go Plan and reapPlans call. Pods are created, polled (get), listed and deleted; a run's
# credentials secret and module config map are only created, listed and deleted, never read back (no get or watch).
grep -A1 'resources: \[pods\]$' <<<"$role" | grep -q 'verbs: \[create, get, list, delete\]' || { echo "estimates Role: pods create, get, list, delete"; exit 1; }
grep -A1 'resources: \[secrets, configmaps\]$' <<<"$role" | grep -q 'verbs: \[create, list, delete\]' || { echo "estimates Role: secrets and config maps create, list, delete only"; exit 1; }
if grep -E 'secrets|configmaps' -A1 <<<"$role" | grep -qE '\b(get|watch)\b'; then echo "estimates Role: never get or watch secrets or config maps"; exit 1; fi
grep -A2 'resources: \[pods/log\]' <<<"$role" | grep -q 'verbs: \[get\]' || { echo "estimates Role: pods/log get only"; exit 1; }
grep -A2 'resources: \[networkpolicies\]' <<<"$role" | grep -q 'verbs: \[create\]' || { echo "estimates Role: networkpolicies create only"; exit 1; }
rb=$(docof RoleBinding)
for want in 'namespace: crucible-estimates' 'kind: Role, name: crucible-estimates' 'kind: ServiceAccount, name: crucible, namespace: default'; do
  grep -q -- "$want" <<<"$rb" || { echo "estimates RoleBinding: missing $want"; exit 1; }
done
vap=$(docof ValidatingAdmissionPolicy)
grep -q "object.metadata.name == 'crucible-estimates'" <<<"$vap" || { echo "admission: crucible serve may create crucible-estimates"; exit 1; }
grep -q "namespaceObject.metadata.name.startsWith('lab-') || namespaceObject.metadata.name == 'crucible-estimates'" <<<"$vap" ||
  { echo "admission: writes only in lab-* and crucible-estimates"; exit 1; }
if grep -qE "crucible-estimates|kind: Role$|kind: Namespace$" <<<"$rbac"; then echo "estimates RBAC only with aws labs"; exit 1; fi
if helm template t "$chart" $aws --set clusterLabs.enabled=false >/dev/null 2>&1; then echo "aws labs need cluster labs"; exit 1; fi
if helm template t "$chart" $base --set awsLabs.enabled=true >/dev/null 2>&1; then echo "aws labs need the lab account's role ARNs"; exit 1; fi
# Hosted cluster labs: a vCluster per lab in lab-<id> on Crucible's cluster. Off by default; when on, Crucible may create
# only the installer's account and its binding to crucible-vcluster, and only Crucible marks a pod as the control plane.
if grep -qE 'CRUCIBLE_HOSTED_CLUSTER_|CRUCIBLE_NAMESPACE|crucible-vcluster|crucible-lab-namespace|crucible-lab-control-label|crucible-lab-installer-binding|crucible-lab-external-ips|crucible-lab-toolbox|crucible-capacity|serviceaccounts|endpoints|nodes' <<<"$out"; then
  echo "hosted cluster labs must be opt-in"; exit 1
fi
hosted="$base --set hostedClusterLabs.enabled=true --set toolboxImage=x@sha256:y"
hout=$(helm template t "$chart" $hosted)
grep -q 'name: CRUCIBLE_HOSTED_CLUSTER_LABS, value: "1"' <<<"$hout" || { echo "missing: CRUCIBLE_HOSTED_CLUSTER_LABS"; exit 1; }
grep -q 'name: CRUCIBLE_HOSTED_CLUSTER_MAX_LABS, value: "3"' <<<"$hout" || { echo "missing: CRUCIBLE_HOSTED_CLUSTER_MAX_LABS, default 3"; exit 1; }
grep -q 'name: CRUCIBLE_HOSTED_CLUSTER_MAX_LABS, value: "5"' <<<"$(helm template t "$chart" $hosted --set hostedClusterLabs.maxLabs=5)" ||
  { echo "hostedClusterLabs.maxLabs must reach the API"; exit 1; }
for n in 0 -1; do
  if err=$(helm template t "$chart" $hosted --set hostedClusterLabs.maxLabs=$n 2>&1 >/dev/null); then echo "hostedClusterLabs.maxLabs=$n must fail"; exit 1; fi
  grep -q 'hostedClusterLabs.maxLabs must be at least 1' <<<"$err" || { echo "maxLabs=$n failed, but not by the guard: $err"; exit 1; }
done
grep -q 'name: CRUCIBLE_HOSTED_CLUSTER_MAX_NAMESPACE_LABS, value: "8"' <<<"$hout" || { echo "missing: CRUCIBLE_HOSTED_CLUSTER_MAX_NAMESPACE_LABS, default 8"; exit 1; }
grep -q 'name: CRUCIBLE_HOSTED_CLUSTER_MAX_NAMESPACE_LABS, value: "5"' <<<"$(helm template t "$chart" $hosted --set hostedClusterLabs.maxNamespaceLabs=5)" ||
  { echo "hostedClusterLabs.maxNamespaceLabs must reach the API"; exit 1; }
for n in 0 -1; do
  if err=$(helm template t "$chart" $hosted --set hostedClusterLabs.maxNamespaceLabs=$n 2>&1 >/dev/null); then echo "hostedClusterLabs.maxNamespaceLabs=$n must fail"; exit 1; fi
  grep -q 'hostedClusterLabs.maxNamespaceLabs must be at least 1' <<<"$err" || { echo "maxNamespaceLabs=$n failed, but not by the guard: $err"; exit 1; }
done
# The room for hosted labs: the per-lab ceiling, the system reserve and Crucible's namespace reach the API.
for want in 'name: CRUCIBLE_HOSTED_CLUSTER_MAX_LAB, value: "cpu=4,cpu_limit=16,memory=8Gi,memory_limit=16Gi,pods=100,storage=50Gi"' \
  'name: CRUCIBLE_HOSTED_CLUSTER_SYSTEM_RESERVE, value: "cpu=500m,memory=1Gi"' 'name: CRUCIBLE_NAMESPACE, value: "default"'; do
  grep -q -- "$want" <<<"$hout" || { echo "missing: $want"; exit 1; }
done
grep -q 'name: CRUCIBLE_HOSTED_CLUSTER_MAX_LAB, value: "cpu=4,cpu_limit=16,memory=12Gi,memory_limit=16Gi,pods=150,storage=50Gi"' \
  <<<"$(helm template t "$chart" $hosted --set hostedClusterLabs.maxLab.memory=12Gi --set hostedClusterLabs.maxLab.pods=150)" ||
  { echo "hostedClusterLabs.maxLab must reach the API, each value over its default"; exit 1; }
grep -q 'name: CRUCIBLE_HOSTED_CLUSTER_SYSTEM_RESERVE, value: "cpu=1,memory=2Gi"' \
  <<<"$(helm template t "$chart" $hosted --set hostedClusterLabs.systemReserve.cpu=1 --set hostedClusterLabs.systemReserve.memory=2Gi)" ||
  { echo "hostedClusterLabs.systemReserve must reach the API"; exit 1; }
hrbac=$(helm template t "$chart" $hosted --show-only templates/rbac.yaml)
named() { awk -v k="kind: $1\n" -v n="[{ ]name: $2[ ,}\n]" 'BEGIN{RS="\n---\n"} index($0, k) && $0 ~ n' <<<"$hrbac"; }   # one rendered object
vc=$(named ClusterRole crucible-vcluster)
for want in 'resources: \[configmaps, secrets, services, pods, pods/attach, pods/portforward, pods/exec, persistentvolumeclaims\]' \
  'resources: \[pods/status, pods/ephemeralcontainers\]' 'resources: \[statefulsets, replicasets, deployments\]' \
  'resources: \[endpointslices\]' 'resources: \[leases\]' 'resources: \[volumesnapshots\]' \
  'resources: \[serviceaccounts\]' 'resources: \[roles, rolebindings\]'; do
  grep -q -- "$want" <<<"$vc" || { echo "crucible-vcluster: missing $want"; exit 1; }
done
grep -A2 'resources: \[deployments\]' <<<"$vc" | grep -q 'verbs: \[create, delete\]' || { echo "crucible-vcluster: helm creates and deletes the vCluster's Deployment"; exit 1; }
if grep -qE '"\*"|- \*$|\[\*\]|escalate|impersonate|\bbind\b|clusterroles|namespaces|nodes' <<<"$vc"; then echo "crucible-vcluster: no wildcards, no escalation, nothing cluster-scoped"; exit 1; fi
cl=$(named ClusterRole crucible-labs)
grep -A1 'resources: \[serviceaccounts\]' <<<"$cl" | grep -q 'verbs: \[create\]' || { echo "crucible-labs: serviceaccounts create only"; exit 1; }
grep -A1 'resources: \[rolebindings\]' <<<"$cl" | grep -q 'verbs: \[create\]' || { echo "crucible-labs: rolebindings create only"; exit 1; }
grep -A2 'resources: \[clusterroles\]' <<<"$cl" | grep -q 'verbs: \[bind\]' || { echo "crucible-labs: clusterroles bind"; exit 1; }
grep -A2 'resources: \[clusterroles\]' <<<"$cl" | grep -q 'resourceNames: \[crucible-vcluster, crucible-lab-namespace\]' || { echo "crucible-labs: bind only crucible-vcluster and crucible-lab-namespace"; exit 1; }
# A namespace lab's own account: rights in its namespace only, and never a way to widen its fence.
ln=$(named ClusterRole crucible-lab-namespace | grep -v "^ *#")   # the rules, not the comments
for want in 'resources: \[pods, pods/log, pods/exec, pods/attach, pods/portforward, services, configmaps, secrets, persistentvolumeclaims, serviceaccounts\]' \
  'resources: \[endpoints, events, resourcequotas, limitranges\]' 'resources: \[deployments, deployments/scale, statefulsets, statefulsets/scale, replicasets, replicasets/scale, daemonsets\]' \
  'resources: \[jobs, cronjobs\]' 'resources: \[horizontalpodautoscalers\]' 'resources: \[poddisruptionbudgets\]' 'resources: \[leases\]' \
  'resources: \[roles, rolebindings\]' 'resources: \[networkpolicies, ingresses\]' 'resources: \[endpointslices\]'; do
  grep -q -- "$want" <<<"$ln" || { echo "crucible-lab-namespace: missing $want"; exit 1; }
done
for ro in 'endpoints, events, resourcequotas, limitranges' 'networkpolicies, ingresses' 'endpointslices'; do
  grep -A1 "resources: \[$ro\]" <<<"$ln" | grep -q 'verbs: \[get, list, watch\]$' || { echo "crucible-lab-namespace: $ro read only"; exit 1; }
done
[ "$(grep -cE 'networkpolicies|ingresses|resourcequotas|limitranges|[[ ]endpoints[],]' <<<"$ln")" = 2 ] ||
  { echo "crucible-lab-namespace: endpoints, networkpolicies, ingresses, quotas and limits only in their read-only rules"; exit 1; }
if grep -qE '"\*"|- \*$|\[\*\]|escalate|impersonate|\bbind\b|clusterroles|clusterrolebindings|namespaces|nodes|gateway\.networking\.k8s\.io|traefik|httproutes|middlewares|pods/ephemeralcontainers|pods/status|services/status' <<<"$ln"; then
  echo "crucible-lab-namespace: no wildcards, no escalation, nothing cluster-scoped, no routes or middlewares"; exit 1
fi
if grep -qE '"\*"|- \*$|\[\*\]|escalate|impersonate|\broles\b' <<<"$cl"; then echo "crucible-labs: no wildcards, no escalation, no roles"; exit 1; fi
# Reading the room: list nodes and resource quotas cluster-wide, and pods only in Crucible's own namespace. Read-only.
grep -A1 'resources: \[nodes, resourcequotas\]' <<<"$cl" | grep -q 'verbs: \[list\]' || { echo "crucible-labs: list nodes and resourcequotas"; exit 1; }
grep -A2 'apiGroups: \[metrics.k8s.io\]' <<<"$cl" | grep -q 'verbs: \[get, list\]' || { echo "crucible-labs: get and list pod metrics"; exit 1; }
sed '/apiGroups: \[metrics.k8s.io\]/,+2d' <<<"$cl" | grep -E -A1 'resources: \[([^]]*, )?pods(, [^]]*)?\]' | grep -q 'verbs: \[[^]]*list' && { echo "crucible-labs: no cluster-wide pod list"; exit 1; }
cap=$(named Role crucible-capacity)
for want in 'namespace: default' 'resources: \[pods\]' 'verbs: \[list\]'; do
  grep -q -- "$want" <<<"$cap" || { echo "capacity Role: missing $want"; exit 1; }
done
[ "$(grep -c 'resources:' <<<"$cap")" = 1 ] || { echo "capacity Role: pods only"; exit 1; }
named RoleBinding crucible-capacity | grep -q 'kind: ServiceAccount, name: crucible, namespace: default' || { echo "capacity RoleBinding: Crucible's account"; exit 1; }
ep=$(named Role crucible-api-endpoint)
for want in 'namespace: default' 'resources: \[endpoints\]' 'verbs: \[get\]' 'resourceNames: \[kubernetes\]'; do
  grep -q -- "$want" <<<"$ep" || { echo "endpoint Role: missing $want"; exit 1; }
done
named RoleBinding crucible-api-endpoint | grep -q 'kind: ServiceAccount, name: crucible, namespace: default' || { echo "endpoint RoleBinding: Crucible's account"; exit 1; }
only=$(named ValidatingAdmissionPolicy crucible-labs-only)
for want in 'operations: \[CREATE\], resources: \[serviceaccounts\]' \
  'apiGroups: \[rbac.authorization.k8s.io\], apiVersions: \[v1\], operations: \[CREATE\], resources: \[rolebindings\]' \
  "request.resource.resource != 'serviceaccounts' || (request.namespace.startsWith('lab-') && object.metadata.name in \['vcluster-installer', 'lab'\])"; do
  grep -q -- "$want" <<<"$only" || { echo "crucible-labs-only: missing $want"; exit 1; }
done
# The binding's shape lives in a policy of its own that matches only role bindings: in crucible-labs-only, the API
# server type-checks roleRef and subjects against every kind it matches and reports each as a warning.
if grep -q 'roleRef' <<<"$only"; then echo "crucible-labs-only: the role binding's shape belongs in crucible-lab-installer-binding"; exit 1; fi
ib=$(named ValidatingAdmissionPolicy crucible-lab-installer-binding)
for want in 'resourceRules:' '- { apiGroups: \[rbac.authorization.k8s.io\], apiVersions: \[v1\], operations: \[CREATE\], resources: \[rolebindings\] }' \
  "expression: \"request.userInfo.username == 'system:serviceaccount:default:crucible'\"" \
  "object.metadata.name == 'vcluster-installer' ? 'crucible-vcluster' : object.metadata.name == 'lab' ? 'crucible-lab-namespace' : ''" \
  "request.namespace.startsWith('lab-') && variables.role != '' &&" \
  "object.roleRef.kind == 'ClusterRole' && object.roleRef.name == variables.role" \
  "size(object.subjects) == 1" "object.subjects\[0\].kind == 'ServiceAccount'" "object.subjects\[0\].name == object.metadata.name" \
  "object.subjects\[0\].namespace == request.namespace" \
  "message: crucible serve may only bind crucible-vcluster to a lab-<id> namespace's own vcluster-installer, or crucible-lab-namespace to its own lab"; do
  grep -q -- "$want" <<<"$ib" || { echo "crucible-lab-installer-binding: missing $want"; exit 1; }
done
[ "$(grep -c 'resources:' <<<"$ib")" = 1 ] || { echo "crucible-lab-installer-binding matches role bindings only"; exit 1; }
named ValidatingAdmissionPolicyBinding crucible-lab-installer-binding | grep -q 'validationActions: \[Deny\]' || { echo "missing: the installer binding policy's binding"; exit 1; }
guard=$(named ValidatingAdmissionPolicy crucible-lab-control-label)
for want in 'operations: \[CREATE, UPDATE\], resources: \[pods, "pods/\*"\]' "request.namespace.startsWith('lab-')" \
  "'system:serviceaccount:default:crucible'" "'system:serviceaccount:kube-system:replicaset-controller'" "'system:kube-controller-manager'" \
  "oldObject.metadata.labels\['crucible.io/part'\] == object.metadata.labels\['crucible.io/part'\]" \
  "message: only Crucible may mark a lab pod as part of the lab's control plane"; do
  grep -q -- "$want" <<<"$guard" || { echo "crucible-lab-control-label: missing $want"; exit 1; }
done
if grep -q 'matchConditions' <<<"$guard" && grep -q 'crucible-api-only' <<<"$guard"; then echo "the label guard applies to everyone, not only Crucible"; exit 1; fi
# With aws labs on, the shared namespace rule also admits crucible-estimates: the installer's account and binding must
# still land only in lab-* namespaces, or Crucible could run a pod there as the installer and read the plan secrets.
both=$(helm template t "$chart" $aws --set hostedClusterLabs.enabled=true --set toolboxImage=x@sha256:y --show-only templates/rbac.yaml)
for want in "request.resource.resource != 'serviceaccounts' || (request.namespace.startsWith('lab-') && object.metadata.name in \['vcluster-installer', 'lab'\])" \
  "request.namespace.startsWith('lab-') && variables.role != '' &&"; do
  grep -q -- "$want" <<<"$both" || { echo "aws and hosted labs: the installer's account and binding only in lab-* namespaces: missing $want"; exit 1; }
done
named ValidatingAdmissionPolicyBinding crucible-lab-control-label | grep -q 'validationActions: \[Deny\]' || { echo "missing: the label guard's binding"; exit 1; }
# No lab Service may carry externalIPs (kube-proxy would capture that traffic node-wide), whoever writes it.
xip=$(named ValidatingAdmissionPolicy crucible-lab-external-ips)
for want in 'operations: \[CREATE, UPDATE\], resources: \[services\]' "request.namespace.startsWith('lab-')" \
  "!has(object.spec.externalIPs) || size(object.spec.externalIPs) == 0" \
  "!has(object.spec.type) || object.spec.type != 'ExternalName'"; do
  grep -q -- "$want" <<<"$xip" || { echo "crucible-lab-external-ips: missing $want"; exit 1; }
done
grep -q 'crucible-api-only' <<<"$xip" && { echo "the externalIPs guard applies to everyone"; exit 1; }
# Only Crucible makes or changes a lab's pod lab (its checks run there); the kubelet's pods/status stays free.
lbox=$(named ValidatingAdmissionPolicy crucible-lab-toolbox | grep -v "^ *#")
for want in 'operations: \[CREATE, UPDATE\], resources: \[pods, pods/ephemeralcontainers\] }' \
  "expression: \"request.namespace.startsWith('lab-') && object.metadata.name == 'lab'\"" \
  "expression: \"request.userInfo.username == 'system:serviceaccount:default:crucible'\"" \
  'message: only Crucible may create or change a lab.s pod lab'; do
  grep -q -- "$want" <<<"$lbox" || { echo "crucible-lab-toolbox: missing $want"; exit 1; }
done
if grep -qE 'pods/\*|pods/status|pods/binding|DELETE' <<<"$lbox"; then echo "crucible-lab-toolbox: never the kubelet's or scheduler's subresources, nor deletes"; exit 1; fi
named ValidatingAdmissionPolicyBinding crucible-lab-toolbox | grep -A1 'policyName: crucible-lab-toolbox' | grep -q 'validationActions: \[Deny\]' ||
  { echo "missing: the toolbox guard's binding"; exit 1; }
named ValidatingAdmissionPolicyBinding crucible-lab-external-ips | grep -q 'validationActions: \[Deny\]' || { echo "missing: the externalIPs guard's binding"; exit 1; }
# No routing object Traefik reads may land in a lab namespace (every type in the Gateway API and Traefik groups, and
# Ingresses), cluster admins included; without lab web, not even Crucible's own.
lr=$(named ValidatingAdmissionPolicy crucible-lab-routes | grep -v '^ *#')
for want in 'failurePolicy: Fail' \
  'apiGroups: \[gateway.networking.k8s.io, traefik.io, traefik.containo.us\], apiVersions: \["\*"\], operations: \[CREATE, UPDATE\], resources: \["\*"\]' \
  'apiGroups: \[networking.k8s.io\], apiVersions: \[v1\], operations: \[CREATE, UPDATE\], resources: \[ingresses\]' \
  "expression: \"request.namespace.startsWith('lab-')\"" 'expression: "false"'; do
  grep -q -- "$want" <<<"$lr" || { echo "crucible-lab-routes: missing $want"; exit 1; }
done
grep -qE 'DELETE|/status|username' <<<"$lr" && { echo "crucible-lab-routes: never deletes nor status, and applies to everyone"; exit 1; }
named ValidatingAdmissionPolicyBinding crucible-lab-routes | grep -q 'validationActions: \[Deny\]' || { echo "missing: the routing objects guard's binding"; exit 1; }
if err=$(helm template t "$chart" $base --set hostedClusterLabs.enabled=true 2>&1 >/dev/null); then echo "hosted cluster labs need toolboxImage"; exit 1; fi
grep -q 'hostedClusterLabs.enabled needs' <<<"$err" || { echo "hosted without toolboxImage failed, but not by the guard"; exit 1; }
if helm template t "$chart" $hosted --set clusterLabs.enabled=false >/dev/null 2>&1; then echo "hosted cluster labs need clusterLabs.enabled"; exit 1; fi
helm template t "$chart" $base --set hostedClusterLabs.enabled=true --set clusterLabs.enabled=true --set toolboxImage=x --show-only templates/rbac.yaml >/dev/null ||
  { echo "the cluster-check render of hosted cluster labs must work"; exit 1; }
# Lab web (spec 2026-12-06 §2.3): hosted labs' web UIs behind Traefik's Gateway provider. Only with labWeb.domain and
# hosted cluster labs; then the Gateway, the API's four settings, route and middleware rights, and three guards.
lw='CRUCIBLE_LAB_WEB_|kind: Gateway$|httproutes|middlewares|crucible-lab-web|crucible.io/lab-web'
if grep -qE "$lw" <<<"$out$hout"; then echo "lab web must be opt-in (labWeb.domain)"; exit 1; fi
helm template t "$chart" $hosted --set labWeb.domain=a-1.Lab.localhost:8080 >/dev/null || { echo "labWeb.domain a-1.Lab.localhost:8080 must render"; exit 1; }
if grep -qE "$lw" <<<"$(helm template t "$chart" $base --set labWeb.domain=lab.localhost)"; then echo "lab web needs hosted cluster labs"; exit 1; fi
web="$hosted --set labWeb.domain=lab.localhost:18081"
wout=$(helm template t "$chart" $web)
for want in 'name: CRUCIBLE_LAB_WEB_DOMAIN, value: "lab.localhost:18081"' \
  'name: CRUCIBLE_LAB_WEB_AUTH_URL, value: "http://crucible.default.svc.cluster.local/api/lab-web/auth"' \
  'name: CRUCIBLE_LAB_WEB_GATEWAY, value: "default/crucible-labs"' 'name: CRUCIBLE_LAB_WEB_PROXY_NAMESPACE, value: "kube-system"'; do
  grep -q -- "$want" <<<"$wout" || { echo "lab web: missing $want"; exit 1; }
done
grep -q 'name: CRUCIBLE_LAB_WEB_PROXY_NAMESPACE, value: "traefik"' <<<"$(helm template t "$chart" $web --set labWeb.proxyNamespace=traefik)" ||
  { echo "labWeb.proxyNamespace must reach the API"; exit 1; }
gw=$(helm template t "$chart" $web --show-only templates/labweb.yaml)
for want in 'kind: Gateway$' 'name: crucible-labs' 'gatewayClassName: traefik' '- name: labs$' 'protocol: HTTP$' 'port: 8000$' \
  'hostname: "\*.lab.localhost"$' 'kind: HTTPRoute' 'from: Selector' 'matchLabels: { crucible.io/lab-web: "true" }'; do
  grep -q -- "$want" <<<"$gw" || { echo "lab web Gateway: missing $want"; exit 1; }
done
for bad in 'lab.localhost/x' "lab'localhost" 'lab.localhost:' 'lab..localhost' 'lab.-localhost' 'lab-.localhost' '.lab.localhost'; do
  if helm template t "$chart" $hosted --set labWeb.domain="$bad" >/dev/null 2>&1; then echo "labWeb.domain $bad must fail"; exit 1; fi
done
hrbac=$(helm template t "$chart" $web --show-only templates/rbac.yaml)   # named reads hrbac
cl=$(named ClusterRole crucible-labs)
for r in 'gateway.networking.k8s.io\]$' 'traefik.io\]$'; do
  grep -A2 "apiGroups: \[$r" <<<"$cl" | grep -q 'verbs: \[create, get, delete\]' || { echo "crucible-labs: create, get, delete in $r"; exit 1; }
done
grep -A1 'apiGroups: \[gateway.networking.k8s.io\]' <<<"$cl" | grep -q 'resources: \[httproutes\]$' || { echo "crucible-labs: httproutes only"; exit 1; }
grep -A1 'apiGroups: \[traefik.io\]' <<<"$cl" | grep -q 'resources: \[middlewares\]$' || { echo "crucible-labs: middlewares only"; exit 1; }
only=$(named ValidatingAdmissionPolicy crucible-labs-only)
for want in 'apiGroups: \[gateway.networking.k8s.io\], apiVersions: \[v1\], operations: \[CREATE, DELETE\], resources: \[httproutes\]' \
  'apiGroups: \[traefik.io\], apiVersions: \[v1alpha1\], operations: \[CREATE, DELETE\], resources: \[middlewares\]' \
  "!(request.resource.resource in \['httproutes', 'middlewares'\]) || request.namespace.startsWith('lab-')"; do
  grep -q -- "$want" <<<"$only" || { echo "crucible-labs-only: missing $want"; exit 1; }
done
p=$(named ValidatingAdmissionPolicy crucible-lab-web | grep -v '^ *#')
for want in 'failurePolicy: Fail' \
  'apiGroups: \[gateway.networking.k8s.io\], apiVersions: \[v1\], operations: \[CREATE, UPDATE\], resources: \[httproutes\]' \
  'apiGroups: \[traefik.io\], apiVersions: \[v1alpha1\], operations: \[CREATE, UPDATE\], resources: \[middlewares\]' \
  'apiGroups: \[networking.k8s.io\], apiVersions: \[v1\], operations: \[CREATE, UPDATE\], resources: \[ingresses\]' \
  "expression: \"request.namespace.startsWith('lab-')\"" "expression: \"request.userInfo.username == 'system:serviceaccount:default:crucible'\""; do
  grep -q -- "$want" <<<"$p" || { echo "crucible-lab-web: missing $want"; exit 1; }
done
grep -qE 'DELETE|/status' <<<"$p" && { echo "crucible-lab-web: never deletes (the namespace's own deletion) nor status"; exit 1; }
grep -q 'crucible-api-only' <<<"$p" && { echo "crucible-lab-web applies to everyone, not only Crucible"; exit 1; }
named ValidatingAdmissionPolicy crucible-lab-routes | grep -qF "expression: \"request.resource.group in ['gateway.networking.k8s.io', 'traefik.io', 'networking.k8s.io'] && request.resource.resource in ['httproutes', 'middlewares', 'ingresses']\"" ||
  { echo "crucible-lab-routes: with lab web, only Crucible's own route objects pass (crucible-lab-web then limits them to Crucible)"; exit 1; }
p=$(named ValidatingAdmissionPolicy crucible-lab-web-route | grep -v '^ *#')
for want in 'failurePolicy: Fail' 'operations: \[CREATE, UPDATE\], resources: \[httproutes\] }' "expression: \"request.namespace.startsWith('lab-')\"" \
  "expression: \"'-' + request.namespace.substring(4) + '.lab.localhost'\"" \
  'has(object.spec.hostnames) && size(object.spec.hostnames) > 0 &&' \
  "object.spec.hostnames.all(h, h.endsWith(variables.suffix) && size(h) > size(variables.suffix) &&" \
  "!h.substring(0, size(h) - size(variables.suffix)).contains('.'))" \
  "!has(object.spec.parentRefs) || object.spec.parentRefs.all(p," \
  "p.name == 'crucible-labs' && has(p.namespace) && p.namespace == 'default' &&" \
  "(!has(p.group) || p.group == 'gateway.networking.k8s.io') && (!has(p.kind) || p.kind == 'Gateway'))"; do
  grep -q -- "$want" <<<"$p" || { echo "crucible-lab-web-route: missing $want"; exit 1; }
done
[ "$(grep -c 'resources:' <<<"$p")" = 1 ] || { echo "crucible-lab-web-route matches HTTPRoutes only"; exit 1; }
grep -q 'crucible-api-only' <<<"$p" && { echo "crucible-lab-web-route applies to everyone, Crucible and cluster admins included"; exit 1; }
p=$(named ValidatingAdmissionPolicy crucible-lab-web-endpoints | grep -v '^ *#')
for want in 'failurePolicy: Fail' 'namespaceSelector: { matchLabels: { crucible.io/lab-web: "true" } }' \
  'apiGroups: \[""\], apiVersions: \[v1\], operations: \[CREATE, UPDATE\], resources: \[endpoints\]' \
  'apiGroups: \[discovery.k8s.io\], apiVersions: \[v1\], operations: \[CREATE, UPDATE\], resources: \[endpointslices\]' \
  "'system:serviceaccount:kube-system:endpoint-controller'" "'system:serviceaccount:kube-system:endpointslice-controller'" \
  "'system:serviceaccount:kube-system:endpointslicemirroring-controller'" "'system:kube-controller-manager'"; do
  grep -q -- "$want" <<<"$p" || { echo "crucible-lab-web-endpoints: missing $want"; exit 1; }
done
grep -q 'DELETE' <<<"$p" && { echo "crucible-lab-web-endpoints: never deletes (the namespace's own deletion)"; exit 1; }
for b in crucible-lab-web crucible-lab-web-route crucible-lab-web-endpoints; do
  named ValidatingAdmissionPolicyBinding "$b" | grep -A1 "policyName: $b$" | grep -q 'validationActions: \[Deny\]' || { echo "missing: the binding of $b"; exit 1; }
done
echo "helm chart OK"
# Images: a digest wins over the tag; the pull secret lands on every pod that runs the server image.
dg=sha256:$(printf 'a%.0s' $(seq 64))
dig=$(helm template t "$chart" $base --set image.repository=ghcr.io/platform-infra-org/crucible --set image.tag=1.2.3 --set image.digest=$dg)
grep -q "ghcr.io/platform-infra-org/crucible@$dg" <<<"$dig" || { echo "digest not rendered"; exit 1; }
if grep -q 'crucible:1.2.3' <<<"$dig"; then echo "tag must not render when a digest is set"; exit 1; fi
bare=$(printf 'a%.0s' $(seq 64))
for bad in "$bare" "sha256:abc" "sha256:$(printf 'G%.0s' $(seq 64))"; do
  if err=$(helm template t "$chart" $base --set image.digest="$bad" 2>&1 >/dev/null); then echo "digest $bad must fail"; exit 1; fi
  grep -q 'image.digest must be' <<<"$err" || { echo "digest $bad failed, but not by the guard"; exit 1; }
done
ps=$(helm template t "$chart" $base --set image.pullSecret=ghcr-pull)
want=$(grep -c 'image: "docker.io/library/crucible' <<<"$ps")
got=$(grep -c -- '- name: ghcr-pull' <<<"$ps")
[ "$want" -ge 1 ] && [ "$want" = "$got" ] || { echo "pull secret: $got of $want server-image pods"; exit 1; }
