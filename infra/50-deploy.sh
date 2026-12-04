#!/usr/bin/env bash
# Deploys the model gateway, the factory, the worker pool, the actor templates and the access policies.
source "$(dirname "$0")/lib.sh"
load_config
HARNESS_IMAGE="$(state_get harness-image)"; FACTORY_IMAGE="$(state_get factory-image)"
GATEWAY_IMAGE="$(state_get model-gateway-image)"; WORKER_IMAGE="$(state_get worker-image)"
[[ -n "$HARNESS_IMAGE" && -n "$FACTORY_IMAGE" && -n "$GATEWAY_IMAGE" ]] || die "images not built yet: run make images"
[[ -n "$WORKER_IMAGE" ]] || die "Substrate not installed yet: run make substrate"
export HARNESS_IMAGE FACTORY_IMAGE GATEWAY_IMAGE WORKER_IMAGE
VARS=(PROJECT_ID PREFIX SYSTEM_NS WORKERS_NS ATESPACE GATEWAY_HOST AUDIENCE IDLE_SECONDS WORKERS CLAUDE_MODEL
  CLAUDE_MODEL_LABEL GEMINI_MODEL GEMINI_MODEL_LABEL HARNESS_IMAGE FACTORY_IMAGE GATEWAY_IMAGE WORKER_IMAGE TEMPLATE_NAME)
# shellcheck disable=SC2034 # read through ${!v} in render
TEMPLATE_NAME=""

step "Namespaces and model gateway"
render "$REPO_ROOT/k8s/namespaces.yaml.tmpl" "${VARS[@]}" | kubectl apply -f -
render "$REPO_ROOT/k8s/model-gateway.yaml.tmpl" "${VARS[@]}" | kubectl apply -f -

step "Worker pool (${WORKERS} warm gVisor workers)"
render "$REPO_ROOT/substrate/workerpool.yaml.tmpl" "${VARS[@]}" | kubectl apply -f -

step "Atespace ${ATESPACE} and access for the factory"
kate get atespace "$ATESPACE" >/dev/null 2>&1 || kate create atespace "$ATESPACE" >/dev/null
member="user:system:serviceaccount:${SYSTEM_NS}:factory"
# put_policy SCOPE_FLAGS ROLE: one binding for the factory; replaces the policy (this cluster is dedicated to the demo).
put_policy() {
  local flags=$1 role=$2 cur uid ver
  # shellcheck disable=SC2086
  if printf 'metadata:\n  name: default\nbindings:\n- role: %s\n  members:\n  - %s\n' "$role" "$member" | kate create access-policy $flags -f - >/dev/null 2>&1; then
    return 0
  fi
  # shellcheck disable=SC2086
  cur="$(kate get access-policy $flags -o yaml)"
  grep -q -- "- ${member}" <<<"$cur" && return 0
  uid="$(sed -n 's/^  uid: *//p' <<<"$cur" | head -1)"; ver="$(sed -n 's/^  version: *//p' <<<"$cur" | head -1)"
  # shellcheck disable=SC2086
  printf 'metadata:\n  name: default\n  uid: %s\n  version: %s\nbindings:\n- role: %s\n  members:\n  - %s\n' "$uid" "$ver" "$role" "$member" \
    | kate update access-policy $flags -f - >/dev/null
}
put_policy "-a ${ATESPACE}" editor
put_policy "--global" viewer
ok "${member}: editor on ${ATESPACE}, global viewer (workers)"

step "Actor templates"
# Templates are immutable, so each is named after a hash of its rendered content (image digest, environment,
# limits): changing the image or a setting such as CLAUDE_MODEL creates a new template instead of reusing one.
template_name() { echo "$1-$(TEMPLATE_NAME=x render "$2" "${VARS[@]}" | sha256sum | cut -c1-8)"; }
TEMPLATE_CLAUDE="$(template_name claude-code "$REPO_ROOT/substrate/template-claude-code.yaml.tmpl")"
TEMPLATE_ANTIGRAVITY=""
[[ "$AGY_ACCEPT_TERMS" == "yes" ]] &&
  TEMPLATE_ANTIGRAVITY="$(template_name antigravity "$REPO_ROOT/substrate/template-antigravity.yaml.tmpl")"
create_template() {
  local name=$1 file=$2
  if kate get actor-template "$name" -a "$ATESPACE" >/dev/null 2>&1; then ok "$name exists"; return; fi
  TEMPLATE_NAME="$name" render "$file" "${VARS[@]}" | kate create actor-template -f - >/dev/null
  ok "$name created (building its golden snapshot)"
}
create_template "$TEMPLATE_CLAUDE" "$REPO_ROOT/substrate/template-claude-code.yaml.tmpl"
[[ -n "$TEMPLATE_ANTIGRAVITY" ]] && create_template "$TEMPLATE_ANTIGRAVITY" "$REPO_ROOT/substrate/template-antigravity.yaml.tmpl"
for i in $(seq 1 120); do
  pending=0
  for t in "$TEMPLATE_CLAUDE" $TEMPLATE_ANTIGRAVITY; do
    line="$(kate get actor-templates -a "$ATESPACE" 2>/dev/null | awk -v n="$t" '$2==n')"
    [[ "$(awk '{print $3}' <<<"$line")" =~ ^[0-9a-f-]{36}$ ]] || pending=1
    grep -qi error <<<"$line" && die "template $t failed: $line"
  done
  ((pending == 0)) && break
  ((i == 120)) && die "golden snapshots not ready after 10 minutes"
  sleep 5
done
ok "golden snapshots ready"

step "Factory"
kubectl -n "$SYSTEM_NS" create configmap factory-config --from-literal=TEMPLATE_CLAUDE="$TEMPLATE_CLAUDE" \
  --from-literal=TEMPLATE_ANTIGRAVITY="$TEMPLATE_ANTIGRAVITY" --dry-run=client -o yaml | kubectl apply -f -
render "$REPO_ROOT/k8s/factory.yaml.tmpl" "${VARS[@]}" | kubectl apply -f -
kubectl -n "$SYSTEM_NS" rollout restart deploy/factory >/dev/null
kubectl -n "$SYSTEM_NS" rollout status deploy/model-gateway --timeout=5m
kubectl -n "$SYSTEM_NS" rollout status deploy/factory --timeout=5m
ok "deployed — open the console with: make ui"
