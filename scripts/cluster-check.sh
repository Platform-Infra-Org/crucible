#!/usr/bin/env bash
# M4 acceptance: Forge 101's cluster lab on a local kind cluster standing in for k3s. Docker Desktop cannot run
# sysbox, so lab pods are privileged dind here (CRUCIBLE_CLUSTER_PRIVILEGED=1, dev only). Everything else is real:
# namespaces, quotas, NetworkPolicy (kindnet), exec terminals, and the chart's RBAC + admission policy, because
# both the integration test and crucible serve authenticate as the crucible service account.
# KEEP=1 leaves kind (and the compose stack) running. Never touches AWS.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
# kind and kubectl use this file only, never the user's ~/.kube/config (kind would switch its current-context)
mkdir -p .local/kind
export KUBECONFIG="$root/.local/kind/admin.kubeconfig"
name=crucible-m4
ctx="kind-$name"

for bin in kind kubectl helm docker go; do
  command -v "$bin" >/dev/null || { echo "missing prerequisite: $bin"; exit 1; }
done
minor=$(kind version | sed -n 's/^kind v0\.\([0-9]*\)\..*/\1/p')
[ "${minor:-0}" -ge 24 ] || { echo "kind >= v0.24 is needed (NetworkPolicy); put it in .local/tools (see the M4 plan, Task 8)"; exit 1; }

cleanup() {
  if [ "${KEEP:-0}" != 1 ]; then
    kind delete cluster --name "$name" >/dev/null 2>&1 || true
  else
    echo "KEEP=1: kind cluster $name left running (kubectl --context $ctx …)"
  fi
}
trap cleanup EXIT

echo "== stop a stack an earlier KEEP=1 run left up"
# Its api watches this kind cluster and reaps lab namespaces it has no row for: the integration tests' labs below.
docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/cluster.yml down -v >/dev/null 2>&1 || true

echo "== kind cluster"
kind get clusters 2>/dev/null | grep -qx "$name" || kind create cluster --name "$name" --image "${KIND_NODE_IMAGE:-kindest/node:v1.34.11}" --wait 180s

echo "== crucible service account, RBAC, admission policy and priority class from the chart"
kubectl --context "$ctx" create namespace crucible --dry-run=client -o yaml | kubectl --context "$ctx" apply -f -
render() { # $1 = true for the dev (privileged) policy, false for the production policy (baseline PSA required)
  helm template crucible deploy/helm/crucible -n crucible --set clusterLabs.unsafePrivileged="$1" \
    --set clusterLabs.iUnderstandPrivilegedLabsAreUnsafe="$1" \
    --set backup.bucket=unused --set backup.region=unused --set oidc.issuer=https://unused --show-only templates/rbac.yaml --show-only templates/priorityclass.yaml \
    --set awsLabs.enabled=true --set awsLabs.labRoleArn=unused --set awsLabs.opsRoleArn=unused --set awsLabs.stateBucket=unused \
    --set awsLabs.planRoleArn=unused --set awsLabs.exportBucket=unused --set awsLabs.exportName=unused \
    --set clusterLabs.enabled=true --set hostedClusterLabs.enabled=true --set toolboxImage=crucible-toolbox:e2e \
    | kubectl --context "$ctx" apply -f -   # no -n: the estimates Role and RoleBinding live in crucible-estimates
}
render true

echo "== probe pod (a neighbour the lab must not reach)"
kubectl --context "$ctx" create namespace crucible-probe --dry-run=client -o yaml | kubectl --context "$ctx" apply -f -
kubectl --context "$ctx" -n crucible-probe get pod probe >/dev/null 2>&1 \
  || kubectl --context "$ctx" -n crucible-probe run probe --image=nginx:1.29-alpine --port=80
kubectl --context "$ctx" -n crucible-probe wait --for=condition=Ready pod/probe --timeout=180s
echo "== a stand-in IMDS on the node (kind has none), so the lab IMDS checks below mean the NetworkPolicy blocked it"
docker exec "$name-control-plane" sh -c 'ip addr show dev lo | grep -q 169.254.169.254 || ip addr add 169.254.169.254/32 dev lo'
kubectl --context "$ctx" -n crucible-probe get pod imds >/dev/null 2>&1 || kubectl --context "$ctx" -n crucible-probe apply -f - <<'EOF'
apiVersion: v1
kind: Pod
metadata: { name: imds }
spec:
  hostNetwork: true # nginx on the node's port 80, so 169.254.169.254:80 answers
  containers: [{ name: imds, image: "nginx:1.29-alpine" }]
EOF
kubectl --context "$ctx" -n crucible-probe wait --for=condition=Ready pod/imds --timeout=180s
kubectl --context "$ctx" -n crucible-probe exec probe -- wget -T 3 -q -O /dev/null http://169.254.169.254/ \
  || { echo "the stand-in IMDS is not reachable from an unpoliced pod: the lab IMDS checks would prove nothing"; exit 1; }
probe_ip=$(kubectl --context "$ctx" -n crucible-probe get pod probe -o jsonpath='{.status.podIP}')
api_ip=$(kubectl --context "$ctx" get svc kubernetes -o jsonpath='{.spec.clusterIP}')
node_ip=$(kubectl --context "$ctx" get node -o jsonpath='{.items[0].status.addresses[?(@.type=="InternalIP")].address}')
dns_pod=$(kubectl --context "$ctx" -n kube-system get pod -l k8s-app=kube-dns -o jsonpath='{.items[0].metadata.name}')

echo "== kubeconfigs that authenticate as system:serviceaccount:crucible:crucible"
token=$(kubectl --context "$ctx" -n crucible create token crucible --duration=4h)
mkdir -p .local/kind
sa_kubeconfig() { # $1 = output file, $2 = extra kind flag (--internal for containers on the kind network)
  kind get kubeconfig --name "$name" ${2:-} > "$1"
  kubectl --kubeconfig "$1" config unset "users.$ctx.client-certificate-data" >/dev/null
  kubectl --kubeconfig "$1" config unset "users.$ctx.client-key-data" >/dev/null
  kubectl --kubeconfig "$1" config set-credentials "$ctx" --token="$token" >/dev/null
  chmod 644 "$1" # read by the api container's non-root user; .local/ is git-ignored, the token expires in 4h
}
sa_kubeconfig .local/kind/kubeconfig
sa_kubeconfig .local/kind/kubeconfig-internal --internal
who=$(kubectl --kubeconfig .local/kind/kubeconfig auth whoami 2>&1) || true
[[ $who == *system:serviceaccount:crucible:crucible* ]] \
  || { echo "kubeconfig does not authenticate as the crucible service account: $who"; exit 1; }

echo "== production admission policy (baseline PSA required): the service account cannot create a lab namespace without it"
render false
CRUCIBLE_TEST_KUBECONFIG="$root/.local/kind/kubeconfig" CRUCIBLE_TEST_STRICT=1 \
  go test -tags cluster -run TestClusterPSAPolicy -count=1 -timeout 5m -v ./internal/labs/
render true # the dev policy for the real run: lab pods are privileged on kind

echo "== the admission policies type-check cleanly on the API server"
vaps() { kubectl --context "$ctx" get validatingadmissionpolicy -o jsonpath='{range .items[*]}{.metadata.name} {.metadata.generation} {.status.observedGeneration} {.status.typeChecking.expressionWarnings}{"\n"}{end}'; }
for i in $(seq 31); do
  awk '$2 != $3 { bad=1 } END { exit bad }' <<<"$(vaps)" && break
  [ "$i" -lt 31 ] || { echo "the admission policies were not type-checked within 30s:"; vaps; exit 1; }
  sleep 1
done
if awk 'NF > 3 { print; bad=1 } END { exit !bad }' <<<"$(vaps)"; then echo "admission policy type-check warnings (above)"; exit 1; fi

echo "== aws labs: the service account may delete pods only inside lab namespaces"
kubectl --context "$ctx" create namespace lab-e2edelete --dry-run=client -o yaml | kubectl --context "$ctx" apply -f -
kubectl --context "$ctx" label namespace lab-e2edelete crucible.io/lab=e2edelete --overwrite >/dev/null
kubectl --context "$ctx" -n lab-e2edelete get pod victim >/dev/null 2>&1 \
  || kubectl --context "$ctx" -n lab-e2edelete run victim --image=nginx:1.29-alpine >/dev/null
out=$(kubectl --kubeconfig .local/kind/kubeconfig -n crucible-probe delete pod probe --dry-run=server 2>&1) \
  && { echo "the service account deleted a pod outside lab namespaces: $out"; exit 1; }
[[ $out == *"only create lab pods, policies and terminals inside lab namespaces"* ]] \
  || { echo "pod delete outside lab namespaces failed for the wrong reason: $out"; exit 1; }
kubectl --kubeconfig .local/kind/kubeconfig -n lab-e2edelete delete pod victim --dry-run=server >/dev/null \
  || { echo "the service account cannot delete pods in a lab namespace"; exit 1; }
kubectl --context "$ctx" delete namespace lab-e2edelete --wait=false >/dev/null
echo "denied outside lab namespaces, allowed inside"

echo "== hosted labs: the service account reads the room (nodes, quotas, its own pods) and nothing more"
sa() { kubectl --kubeconfig .local/kind/kubeconfig auth can-i "$@"; }
for can in "list nodes" "list resourcequotas -A" "list pods -n crucible"; do
  sa $can >/dev/null || { echo "the service account cannot $can"; exit 1; }
done
for cannot in "list pods -A" "list pods -n kube-system" "get secrets -n crucible" "update nodes"; do
  sa $cannot >/dev/null 2>&1 && { echo "the service account may $cannot"; exit 1; }
done
echo "reads the room, nothing more"

echo "== toolbox image for cluster labs (the browser run's agent, and hosted labs on kind)"
make toolbox TOOLBOX_TAG=e2e
kind load docker-image crucible-toolbox:e2e --name "$name"

echo "== pre-load the images hosted labs and the tests pull, so a cold run never waits on a registry inside a chart's timeout"
# The vCluster chart's images (vcluster-oss and its kubernetes binaries) come from the chart in the toolbox image; CoreDNS
# is what that vCluster version deploys; the rest are the IMDS guard (labImage), Forge 101's chart and the tests' pods.
vc_images=$(docker run --rm --entrypoint sh crucible-toolbox:e2e -c \
  'helm template vc "$VCLUSTER_CHART" -n lab-x -f /opt/crucible/vcluster/values.yaml' | sed -n 's/^ *image: "\{0,1\}\([^" ]*\)"\{0,1\}$/\1/p' | sort -u)
lab_image=$(sed -n 's/^\tlabImage *= *"\([^"]*\)".*/\1/p' internal/labs/cluster_objects.go)
for img in $vc_images $lab_image "${VCLUSTER_COREDNS_IMAGE:-coredns/coredns:1.12.4}" nginx:1.27-alpine nginx:1.29-alpine busybox:1.37 alpine:3.22; do
  { docker image inspect "$img" >/dev/null 2>&1 || docker pull -q "$img" >/dev/null; } &&
    kind load docker-image "$img" --name "$name" >/dev/null 2>&1 || echo "note: could not pre-load $img; the node pulls it"
done

echo "== hosted cluster lab: Forge 101 in a vCluster on kind, as the crucible service account, isolation included"
CRUCIBLE_TEST_KUBECONFIG="$root/.local/kind/kubeconfig" CRUCIBLE_TEST_ADMIN_KUBECONFIG="$KUBECONFIG" \
  CRUCIBLE_TEST_TOOLBOX=crucible-toolbox:e2e CRUCIBLE_TEST_PROBE_IP="$probe_ip" CRUCIBLE_TEST_API_IP="$api_ip" \
  CRUCIBLE_CLUSTER_PRIVILEGED=1 \
  go test -tags cluster -run TestHostedClusterLabOnKind -count=1 -timeout 25m -v ./internal/labs/

echo "== cluster runner against kind (and an aws lab's workspace and terraform pod cannot reach IMDS)"
CRUCIBLE_TEST_KUBECONFIG="$root/.local/kind/kubeconfig" CRUCIBLE_TEST_PROBE_IP="$probe_ip" CRUCIBLE_TEST_API_IP="$api_ip" \
  CRUCIBLE_TEST_NODE_IP="$node_ip" CRUCIBLE_TEST_DNS_POD="$dns_pod" CRUCIBLE_CLUSTER_PRIVILEGED=1 \
  go test -tags cluster -run 'TestAWSLabEgressOnKind' -count=1 -timeout 20m -v ./internal/labs/

# the agent the spec spawns uses the kind cluster's own kubeconfig, never ~/.kube/config
export CRUCIBLE_E2E_KUBECONFIG="$root/.local/kind/admin.kubeconfig"

echo "== browser: Forge 101 end to end, including the cluster lab"
CLUSTER=1 ./scripts/local-check.sh

echo "🔥 Cluster check passed. The crucible holds."
