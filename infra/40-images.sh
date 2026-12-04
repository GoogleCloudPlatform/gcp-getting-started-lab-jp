#!/usr/bin/env bash
# Builds the harness, factory and model-gateway images with Cloud Build and records their digests.
source "$(dirname "$0")/lib.sh"
load_config
TAG="$(git -C "$REPO_ROOT" rev-parse --short HEAD 2>/dev/null || date +%Y%m%d%H%M%S)"
step "Harness image (Claude Code + Antigravity CLI), tag ${TAG}"
gcloud builds submit "$REPO_ROOT" --region "$REGION" --config "$REPO_ROOT/cloudbuild/harness.yaml" \
  --substitutions "_IMAGE=${IMAGE_REPO}/harness:${TAG},_AGY_ACCEPT_TERMS=${AGY_ACCEPT_TERMS}"
step "factory and model-gateway images"
gcloud builds submit "$REPO_ROOT" --region "$REGION" --config "$REPO_ROOT/cloudbuild/services.yaml" \
  --substitutions "_REPO=${IMAGE_REPO},_TAG=${TAG}"
digest() { gcloud artifacts docker images describe "${IMAGE_REPO}/$1:${TAG}" --format='value(image_summary.digest)'; }
for img in harness factory model-gateway; do
  state_put "${img}-image" "${IMAGE_REPO}/${img}@$(digest "$img")"
  ok "$(state_get "${img}-image")"
done
