#!/usr/bin/env bash
# M1 acceptance: build everything, start Postgres + Keycloak + Crucible, and drive a trainee
# through Forge 101 using only a local (laptop) lab. KEEP=1 leaves the stack running afterwards.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

for bin in docker go node npm git; do
  command -v "$bin" >/dev/null || { echo "missing prerequisite: $bin"; exit 1; }
done
docker compose version >/dev/null || { echo "Docker compose plugin is required"; exit 1; }

echo "== build"
make build
(cd web && npm ci && npm test)

echo "== lint content"
./bin/crucible lint examples/forge-101
./bin/crucible lint examples/forge-102
./bin/crucible lint examples/forge-201
./bin/crucible lint examples/forge-301
./bin/crucible lint examples/forge-401
./bin/crucible lint examples/forge-103
./bin/crucible lint examples/forge-001
./bin/crucible lint examples/platform

echo "== toolbox image for cluster labs (the stack offers them; cached after the first build)"
make toolbox

echo "== seed git repos"
./scripts/seed-git.sh

compose="docker compose -f deploy/compose/docker-compose.yml"
project=local
if [ "${CLUSTER:-0}" = 1 ]; then # scripts/cluster-check.sh: also run Forge 101's cluster lab on kind
  compose="$compose -f deploy/compose/cluster.yml"
  project=cluster
fi
cleanup() {
  if [ "${KEEP:-0}" != 1 ]; then
    $compose down -v >/dev/null 2>&1 || true
  else
    echo "KEEP=1: stack left running at http://localhost:8080 (users: trainee/trainee, leader/leader)"
  fi
}
trap cleanup EXIT

echo "== start stack"
# Every run starts from the seed: a stack a KEEP=1 run left behind (and anything done in it by hand) is wiped first,
# or the specs that expect a fresh trainee (locked modules, a first answer) fail.
$compose down -v >/dev/null 2>&1 || true
$compose up -d --build --wait

echo "== end-to-end"
api=$($compose ps -q api) # the container the e2e runs `crucible labs` in
if [ "$project" = cluster ]; then # Traefik on kind asks this api about lab web, through Crucible's Service (cluster-check.sh)
  ip=$(docker inspect -f '{{with index .NetworkSettings.Networks "kind"}}{{.IPAddress}}{{end}}' "$api")
  kubectl --kubeconfig "$CRUCIBLE_E2E_KUBECONFIG" apply -f - >/dev/null <<EOF
apiVersion: discovery.k8s.io/v1
kind: EndpointSlice
metadata: { name: crucible-api, namespace: crucible, labels: { kubernetes.io/service-name: crucible } }
addressType: IPv4
ports: [{ port: 8080, protocol: TCP }]
endpoints: [{ addresses: ["$ip"], conditions: { ready: true } }]
EOF
fi
(cd e2e && npm install --no-audit --no-fund && npx playwright install chromium \
  && CRUCIBLE_AGENT="$root/bin/crucible" CRUCIBLE_E2E_API="$api" npx playwright test --project="$project")

echo "🔥 Local check passed. The forge holds."
