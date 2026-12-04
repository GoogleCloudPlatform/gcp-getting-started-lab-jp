#!/usr/bin/env bash
# Checks tools, configuration and the project before `make up`.
source "$(dirname "$0")/lib.sh"
load_config
step "Tools"
for t in gcloud kubectl go git make curl python3 gke-gcloud-auth-plugin; do
  command -v "$t" >/dev/null || die "missing tool: $t$([[ $t == gke-gcloud-auth-plugin ]] && echo ' (gcloud components install gke-gcloud-auth-plugin)')"
done
ok "gcloud kubectl go git make curl python3 gke-gcloud-auth-plugin"
[[ "${CLOUD_SHELL:-}" != "true" ]] || die "Agent Substrate can't be installed from Cloud Shell (5 GB home disk). Use a workstation or a VM."
[[ "$MACHINE_TYPE" != e2-* ]] || die "MACHINE_TYPE=$MACHINE_TYPE: Agent Substrate does not support E2 (mixed CPU platforms). Use c3-, c4-, n2- or n4-."
step "Project ${PROJECT_ID}"
gcloud projects describe "$PROJECT_ID" --format='value(projectId)' >/dev/null || die "cannot access project $PROJECT_ID"
ok "project reachable"
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST \
  "https://aiplatform.googleapis.com/v1/projects/${PROJECT_ID}/locations/global/publishers/anthropic/models/${CLAUDE_MODEL}:rawPredict" \
  -H "Authorization: Bearer $(gcloud auth print-access-token)" -H "Content-Type: application/json" \
  -d '{"anthropic_version":"vertex-2023-10-16","max_tokens":1,"messages":[{"role":"user","content":"hi"}]}' || true)
case "$code" in
  200) ok "Claude ${CLAUDE_MODEL} answers on the global endpoint" ;;
  404|403) die "Claude ${CLAUDE_MODEL} is not enabled in this project (HTTP $code). Enable it in Model Garden first." ;;
  *) warn "Claude probe returned HTTP $code (the Agent Platform API may not be enabled yet; 10-gcp.sh enables it)" ;;
esac
if [[ "$AGY_ACCEPT_TERMS" == "yes" ]]; then ok "Antigravity CLI terms accepted (AGY_ACCEPT_TERMS=yes)"; else warn "AGY_ACCEPT_TERMS!=yes: only the Claude Code harness will be offered"; fi
ok "preflight passed"
