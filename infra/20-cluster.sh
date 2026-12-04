#!/usr/bin/env bash
# GKE Standard cluster (rapid 1.37, uniform CPU, Dataplane V2, Workload Identity). Safe to re-run.
source "$(dirname "$0")/lib.sh"
load_config
step "Cluster ${CLUSTER_NAME} (${ZONE}, ${NODE_COUNT} × ${MACHINE_TYPE})"
if gcloud container clusters describe "$CLUSTER_NAME" --location "$ZONE" >/dev/null 2>&1; then
  ok "exists"
else
  disk=pd-balanced
  case "$MACHINE_TYPE" in c4-*|n4-*) disk=hyperdisk-balanced ;; esac
  extra=()
  case "$MACHINE_TYPE" in
    n2-*) extra+=(--min-cpu-platform "Intel Ice Lake") ;;
    n2d-*) extra+=(--min-cpu-platform "AMD Milan") ;;  # one CPU generation: snapshots record CPU features
  esac
  gcloud container clusters create "$CLUSTER_NAME" --location "$ZONE" \
    --release-channel rapid --cluster-version 1.37 \
    --machine-type "$MACHINE_TYPE" --num-nodes "$NODE_COUNT" --disk-type "$disk" --disk-size 100 \
    --enable-dataplane-v2 --workload-pool "${PROJECT_ID}.svc.id.goog" --gateway-api standard \
    --enable-managed-prometheus --scopes https://www.googleapis.com/auth/cloud-platform \
    --labels purpose=software-factory-demo "${extra[@]}"
  ok "created"
fi
start="$(date -u +%Y-%m-%dT%H:%M:%SZ)"; end="$(date -u -d '+7 days' +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -v+7d +%Y-%m-%dT%H:%M:%SZ)"
gcloud container clusters update "$CLUSTER_NAME" --location "$ZONE" --add-maintenance-exclusion-name "${PREFIX}-demo-freeze" \
  --add-maintenance-exclusion-start "$start" --add-maintenance-exclusion-end "$end" \
  --add-maintenance-exclusion-scope no_minor_or_node_upgrades >/dev/null 2>&1 || true
gcloud container clusters get-credentials "$CLUSTER_NAME" --location "$ZONE" >/dev/null
ok "kubeconfig in .kube/config (your ~/.kube/config is untouched)"
kubectl get nodes
