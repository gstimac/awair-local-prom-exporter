#!/usr/bin/env bash
# Builds the image, installs the Helm chart into a throwaway cluster next to a
# fake Awair device, and checks the metrics the exporter serves.
#
# Needs docker, kubectl, helm (override with HELM=) and kind or k3d. Your own
# kubeconfig is not touched.
set -euo pipefail

cd "$(dirname "$0")/.."

helm=${HELM:-helm}
cluster=awair-it-$$
image=awair-local-prom-exporter:integration
work=$(mktemp -d)
export KUBECONFIG="$work/kubeconfig"

if command -v kind >/dev/null; then
  provider=kind
elif command -v k3d >/dev/null; then
  provider=k3d
else
  echo "kind or k3d is required" >&2
  exit 1
fi

cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    echo "--- diagnostics" >&2
    kubectl get pods -o wide >&2 || true
    kubectl logs deployment/exporter --tail=30 >&2 || true
  fi
  if [ "$provider" = kind ]; then
    kind delete cluster --name "$cluster" >/dev/null 2>&1 || true
  else
    k3d cluster delete "$cluster" >/dev/null 2>&1 || true
  fi
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT

docker build -t "$image" .

if [ "$provider" = kind ]; then
  kind create cluster --name "$cluster" --kubeconfig "$KUBECONFIG" --wait 120s
  kind load docker-image "$image" --name "$cluster"
else
  k3d cluster create "$cluster" --no-lb --wait \
    --kubeconfig-update-default=false --kubeconfig-switch-context=false
  k3d kubeconfig get "$cluster" >"$KUBECONFIG"
  k3d image import "$image" --cluster "$cluster"
fi

kubectl apply -f test/fake-awair.yaml
kubectl rollout status deployment/fake-awair --timeout=180s

# 192.0.2.1 is reserved for documentation, so nothing answers there.
"$helm" install exporter charts/awair-local-prom-exporter \
  --set fullnameOverride=exporter \
  --set image.repository="${image%:*}" \
  --set image.tag="${image#*:}" \
  --set pollFrequency=2s \
  --set 'devices={http://fake-awair:8080/air-data/latest,http://192.0.2.1/air-data/latest}' \
  --wait --timeout 180s

scrape() {
  kubectl get --raw /api/v1/namespaces/default/services/exporter:2112/proxy/metrics
}

# Waits until a scrape contains the given line.
expect() {
  for _ in $(seq 1 60); do
    metrics=$(scrape || true)
    if grep -qxF "$1" <<<"$metrics"; then
      echo "ok: $1"
      return
    fi
    sleep 1
  done
  echo "missing: $1" >&2
  grep '^awair' <<<"$metrics" >&2 || true
  return 1
}

fake='{device_address="http://fake-awair:8080/air-data/latest"}'
absent='{device_address="http://192.0.2.1/air-data/latest"}'

expect "awair_climate_up$fake 1"
expect "awair_climate_score$fake 87"
expect "awair_climate_temp_c$fake 21.5"
expect "awair_climate_co2_ppm$fake 600"
expect "awair_climate_up$absent 0"

"$helm" test exporter --timeout 120s

# A device that goes away is reported as down and its readings are removed.
kubectl scale deployment/fake-awair --replicas=0
expect "awair_climate_up$fake 0"
metrics=$(scrape)
if grep -qF "awair_climate_score$fake" <<<"$metrics"; then
  echo "stale reading still exported" >&2
  exit 1
fi

echo "integration test passed"
