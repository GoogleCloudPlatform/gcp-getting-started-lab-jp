#!/usr/bin/env bash
# APIs, snapshot bucket, Artifact Registry, snapshot transfer service account and IAM. Safe to re-run.
source "$(dirname "$0")/lib.sh"
load_config
PN="$(project_number)"
step "Enable APIs"
gcloud services enable container.googleapis.com storage.googleapis.com artifactregistry.googleapis.com \
  cloudbuild.googleapis.com iam.googleapis.com iamcredentials.googleapis.com sts.googleapis.com \
  aiplatform.googleapis.com monitoring.googleapis.com logging.googleapis.com cloudtrace.googleapis.com
ok "APIs enabled"

step "Snapshot bucket gs://${BUCKET}"
gcloud storage buckets describe "gs://${BUCKET}" >/dev/null 2>&1 || \
  gcloud storage buckets create "gs://${BUCKET}" --location "$REGION" --uniform-bucket-level-access --public-access-prevention
# Session snapshots contain code and conversations: delete them 30 days after they were written.
# Golden snapshots (tags) live under .../tags/ and are kept, or templates would stop working.
lc="$(mktemp)"
printf '{"rule":[{"action":{"type":"Delete"},"condition":{"age":30,"matchesPrefix":["atespaces/%s/actors/"]}}]}\n' "$ATESPACE" > "$lc"
gcloud storage buckets update "gs://${BUCKET}" --lifecycle-file="$lc" >/dev/null
rm -f "$lc"
ok "private bucket, 30-day lifecycle on session snapshots"

step "Artifact Registry ${AR_REPO}"
gcloud artifacts repositories describe "$AR_REPO" --location "$REGION" >/dev/null 2>&1 || \
  gcloud artifacts repositories create "$AR_REPO" --repository-format=docker --location "$REGION" --description "Software Factory on GKE"
ok "${IMAGE_REPO}"

GSA="${SNAPSHOT_GSA_NAME}@${PROJECT_ID}.iam.gserviceaccount.com"
step "Snapshot transfer service account"
gcloud iam service-accounts describe "$GSA" >/dev/null 2>&1 || \
  gcloud iam service-accounts create "$SNAPSHOT_GSA_NAME" --display-name "Software Factory: Substrate snapshot transfers"
ok "$GSA"

step "IAM"
bucket_bind() { retry gcloud storage buckets add-iam-policy-binding "gs://${BUCKET}" --member="$1" --role="$2" --condition=None; }
repo_bind() { retry gcloud artifacts repositories add-iam-policy-binding "$AR_REPO" --location "$REGION" --member="$1" --role="$2"; }
for sa in atelet ate-api-server; do
  p="$(wi_principal ate-system "$sa")"
  bucket_bind "$p" roles/storage.objectAdmin
  bucket_bind "$p" roles/storage.bucketViewer
  repo_bind "$p" roles/artifactregistry.reader
done
bucket_bind "serviceAccount:${GSA}" roles/storage.objectAdmin
bucket_bind "serviceAccount:${GSA}" roles/storage.bucketViewer
retry gcloud iam service-accounts add-iam-policy-binding "$GSA" --member="$(wi_principal ate-system ate-api-server)" \
  --role=roles/iam.serviceAccountTokenCreator --condition=None
COMPUTE_SA="serviceAccount:${PN}-compute@developer.gserviceaccount.com"
bucket_bind "$COMPUTE_SA" roles/storage.objectViewer
repo_bind "$COMPUTE_SA" roles/artifactregistry.reader
# Cloud Build pushes the images (projects use either the legacy Cloud Build account or the compute account).
repo_bind "$COMPUTE_SA" roles/artifactregistry.writer
repo_bind "serviceAccount:${PN}@cloudbuild.gserviceaccount.com" roles/artifactregistry.writer || true
# Only the model gateway may call the Agent Platform.
retry gcloud projects add-iam-policy-binding "$PROJECT_ID" --member="$(wi_principal "$SYSTEM_NS" model-gateway)" \
  --role=roles/aiplatform.user --condition=None
ok "IAM bound (propagation can take a couple of minutes)"
