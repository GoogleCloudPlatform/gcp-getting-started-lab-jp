#!/usr/bin/env bash
# Deletes everything `make up` created. Asks first unless YES=1. Stops at the first failure (local state is kept,
# so it can be re-run); a resource that is already gone counts as deleted.
source "$(dirname "$0")/lib.sh"
load_config
GSA="${SNAPSHOT_GSA_NAME}@${PROJECT_ID}.iam.gserviceaccount.com"
cat <<MSG
This deletes, in project ${PROJECT_ID}:
  cluster ${CLUSTER_NAME} (${ZONE}) and its persistent disks (Agent Substrate's 500 GiB database volume),
  bucket gs://${BUCKET} (all snapshots), registry ${AR_REPO} (${REGION}),
  service account ${GSA}, and the model gateway's roles/aiplatform.user binding.
MSG
if [[ "${YES:-}" != "1" ]]; then
  read -r -p "Type the project id to continue: " answer
  [[ "$answer" == "$PROJECT_ID" ]] || die "aborted"
fi

# delete_or_absent WHAT CMD...: runs a delete command; a missing resource counts as deleted, any other error stops.
delete_or_absent() {
  local what=$1 out
  shift
  if out="$("$@" 2>&1)"; then ok "$what deleted"; return 0; fi
  if grep -qiE 'not ?found|NOT_FOUND|404|does not exist' <<<"$out"; then ok "$what already gone"; return 0; fi
  printf '%s\n' "$out" >&2
  die "could not delete $what (output above); nothing after it was deleted and local state is kept"
}

step "Agent Substrate database volume"
# GKE keeps PersistentVolume disks when a cluster is deleted, so release the claims first and remember the disks.
disks=""
if kubectl version --request-timeout=15s >/dev/null 2>&1; then
  disks="$(kubectl get pv -o jsonpath='{range .items[*]}{.spec.csi.volumeHandle}{"\n"}{end}' 2>/dev/null || true)"
  kubectl -n ate-system delete statefulset postgres --ignore-not-found --wait=true --timeout=5m >/dev/null
  kubectl delete pvc --all --all-namespaces --wait=true --timeout=5m >/dev/null
  for _ in $(seq 1 60); do [[ -z "$(kubectl get pv -o name 2>/dev/null)" ]] && break; sleep 5; done
  ok "claims released ($(wc -w <<<"$disks") disk(s))"
else
  warn "cluster not reachable; checking for leftover disks after the cluster step"
fi

step "Cluster"
delete_or_absent "cluster ${CLUSTER_NAME}" gcloud container clusters delete "$CLUSTER_NAME" --location "$ZONE" --quiet

step "Persistent disks"
for handle in $disks; do  # projects/<p>/zones/<z>/disks/<name>
  delete_or_absent "disk ${handle##*/}" gcloud compute disks delete "${handle##*/}" \
    --zone "$(cut -d/ -f4 <<<"$handle")" --project "$PROJECT_ID" --quiet
done
left="$(gcloud compute disks list --project "$PROJECT_ID" --filter="labels.goog-k8s-cluster-name=${CLUSTER_NAME} AND -users:*" \
  --format='value(name,zone.basename())' 2>/dev/null || true)"
if [[ -n "$left" ]]; then
  warn "unattached disks labelled for cluster ${CLUSTER_NAME} remain (from an earlier cluster of the same name?):"
  printf '    %s\n' "$left" >&2
  warn "delete them with: gcloud compute disks delete NAME --zone ZONE --project ${PROJECT_ID}"
fi

step "Bucket"
delete_or_absent "bucket gs://${BUCKET}" gcloud storage rm -r "gs://${BUCKET}" --quiet
step "Artifact Registry"
delete_or_absent "registry ${AR_REPO}" gcloud artifacts repositories delete "$AR_REPO" --location "$REGION" --quiet
step "IAM"
delete_or_absent "roles/aiplatform.user binding" gcloud projects remove-iam-policy-binding "$PROJECT_ID" \
  --member="$(wi_principal "$SYSTEM_NS" model-gateway)" --role=roles/aiplatform.user --condition=None
delete_or_absent "service account ${GSA}" gcloud iam service-accounts delete "$GSA" --quiet
rm -rf "$REPO_ROOT/.kube" "$STATE_DIR"
ok "done"
