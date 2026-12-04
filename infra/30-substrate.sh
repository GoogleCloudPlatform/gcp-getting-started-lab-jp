#!/usr/bin/env bash
# Installs Agent Substrate v1.0.0 (published images, gVisor) and builds kubectl-ate into .state/bin. Safe to re-run.
source "$(dirname "$0")/lib.sh"
load_config
SRC="$STATE_DIR/substrate"
step "Substrate checkout @ ${SUBSTRATE_REF}"
[[ -d "$SRC/.git" ]] || git clone --quiet https://github.com/agent-substrate/substrate "$SRC"
git -C "$SRC" fetch --quiet --tags origin && git -C "$SRC" checkout --quiet "$SUBSTRATE_REF"
ok "$(git -C "$SRC" describe --tags --always)"
step "kubectl-ate"
mkdir -p "$STATE_DIR/bin"
(cd "$SRC" && go build -o "$STATE_DIR/bin/kubectl-ate" ./cmd/kubectl-ate)
ok ".state/bin/kubectl-ate"
step "Deploy ate-system"
# Only the factory may reach actors through atenet-router. ATE_EXTRA_INGRESS_IDS (comma-separated) adds more,
# e.g. spiffe://cluster.local/ns/ate-system/sa/atenet-client for `kubectl ate proxy` while debugging.
ids="spiffe://cluster.local/ns/${SYSTEM_NS}/sa/factory${ATE_EXTRA_INGRESS_IDS:+,${ATE_EXTRA_INGRESS_IDS}}"
export CLUSTER_LOCATION="$ZONE" BUCKET_NAME="$BUCKET"
(cd "$SRC" && go run ./cmd/ate-setup deploy ate-system \
  --sandbox-classes=gvisor \
  --credential-provider='{"name":"k8s.io"}' \
  --snapshot-location="gs://${BUCKET}/" \
  --snapshot-transfer-gsa-name="$SNAPSHOT_GSA_NAME" \
  --ingress-allowed-spiffe-ids="$ids" \
  --image-repo "$SUBSTRATE_IMAGE_REPO" --image-tag "$SUBSTRATE_REF")
kubectl -n ate-system wait --for=condition=Available deploy --all --timeout=10m
kubectl -n ate-system rollout status ds/atelet --timeout=10m
worker="${SUBSTRATE_IMAGE_REPO}/ateworker-gvisor:${SUBSTRATE_REF}@$(cd "$SRC" && go run github.com/google/go-containerregistry/cmd/crane@latest digest "${SUBSTRATE_IMAGE_REPO}/ateworker-gvisor:${SUBSTRATE_REF}")"
state_put worker-image "$worker"
ok "Agent Substrate ready; worker image $worker"
