# Shared helpers for the infra scripts. Source me.
# shellcheck shell=bash
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STATE_DIR="$REPO_ROOT/.state"
step() { printf '\n\033[1;34m==> %s\033[0m\n' "$*"; }
ok()   { printf '  \033[32m✓\033[0m %s\n' "$*"; }
warn() { printf '  \033[33m!\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[31mERROR:\033[0m %s\n' "$*" >&2; exit 1; }

# free_port prints a free local TCP port; port_free PORT succeeds if nothing listens on PORT.
free_port() { python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
port_free() { python3 -c 'import socket, sys; socket.socket().bind(("127.0.0.1", int(sys.argv[1])))' "$1" 2>/dev/null; }

# forward_factory [PORT] port-forwards the factory on PORT (a free port when empty), waits until that port
# answers as this factory, and sets FACTORY_URL and FORWARD_PID. It refuses a busy port, so tests never talk
# to another program that happens to listen there.
forward_factory() {
  local port="${1:-}"
  if [[ -n "$port" ]]; then
    port_free "$port" || die "port $port is in use by another program (leave the port unset to pick a free one)"
  else
    port="$(free_port)"
  fi
  kubectl -n "$SYSTEM_NS" port-forward svc/factory "${port}:8080" >/dev/null 2>&1 &
  FORWARD_PID=$!
  for _ in $(seq 1 30); do
    kill -0 "$FORWARD_PID" 2>/dev/null || die "kubectl port-forward on port $port exited"
    if curl -sf "http://localhost:${port}/api/config" | grep -q '"harnesses"'; then
      export FACTORY_URL="http://localhost:${port}"
      return 0
    fi
    sleep 1
  done
  die "the factory did not answer on port $port"
}

load_config() {
  local f="${CONFIG_FILE:-$REPO_ROOT/config.env}"
  [[ -f "$f" ]] || die "missing $f — run: cp config.env.example config.env, then set PROJECT_ID"
  set -a
  # shellcheck disable=SC1090
  source "$f"
  set +a
  [[ -n "${PROJECT_ID:-}" ]] || die "PROJECT_ID is not set in $f"
  PREFIX="${PREFIX:-sf}"; REGION="${REGION:-asia-northeast1}"; ZONE="${ZONE:-asia-northeast1-b}"
  NODE_COUNT="${NODE_COUNT:-4}"; MACHINE_TYPE="${MACHINE_TYPE:-n2d-standard-4}"; WORKERS="${WORKERS:-10}"
  IDLE_SECONDS="${IDLE_SECONDS:-30}"; AGY_ACCEPT_TERMS="${AGY_ACCEPT_TERMS:-no}"
  CLAUDE_MODEL="${CLAUDE_MODEL:-claude-sonnet-5-5}"; CLAUDE_MODEL_LABEL="${CLAUDE_MODEL_LABEL:-Claude Sonnet 5.5}"
  GEMINI_MODEL="${GEMINI_MODEL:-gemini-4-neon}"; GEMINI_MODEL_LABEL="${GEMINI_MODEL_LABEL:-Gemini 4 Neon}"
  CLUSTER_NAME="${PREFIX}-factory"
  SYSTEM_NS="${PREFIX}-system"
  WORKERS_NS="${PREFIX}-workers"
  ATESPACE="${PREFIX}-factory"
  BUCKET="${PROJECT_ID}-${PREFIX}-snapshots"
  AR_REPO="${PREFIX}-demo"
  IMAGE_REPO="${REGION}-docker.pkg.dev/${PROJECT_ID}/${AR_REPO}"
  SNAPSHOT_GSA_NAME="${PREFIX}-ate-snapshot"
  GATEWAY_HOST="model-gateway.${SYSTEM_NS}.svc.cluster.local"
  AUDIENCE="sf-model-gateway"
  SUBSTRATE_REF="v1.0.0"
  SUBSTRATE_IMAGE_REPO="ghcr.io/agent-substrate/substrate"
  export PROJECT_ID PREFIX REGION ZONE NODE_COUNT MACHINE_TYPE WORKERS IDLE_SECONDS AGY_ACCEPT_TERMS \
    CLAUDE_MODEL CLAUDE_MODEL_LABEL GEMINI_MODEL GEMINI_MODEL_LABEL CLUSTER_NAME SYSTEM_NS WORKERS_NS ATESPACE \
    BUCKET AR_REPO IMAGE_REPO SNAPSHOT_GSA_NAME GATEWAY_HOST AUDIENCE SUBSTRATE_REF SUBSTRATE_IMAGE_REPO
  # Never touch the user's ~/.kube/config: this repo keeps its own.
  export KUBECONFIG="$REPO_ROOT/.kube/config"
  export CLOUDSDK_CORE_PROJECT="$PROJECT_ID" GOWORK=off
  mkdir -p "$STATE_DIR" "$REPO_ROOT/.kube"
}

project_number() { gcloud projects describe "$PROJECT_ID" --format='value(projectNumber)'; }
wi_principal() { echo "principal://iam.googleapis.com/projects/$(project_number)/locations/global/workloadIdentityPools/${PROJECT_ID}.svc.id.goog/subject/ns/$1/sa/$2"; }
retry() { local _; for _ in 1 2 3 4 5 6; do "$@" >/dev/null 2>&1 && return 0; sleep 5; done; "$@" >/dev/null; }
kate() { kubectl ate "$@" 2> >(grep -v 'no --token-file given' >&2); }
state_put() { printf '%s\n' "$2" > "$STATE_DIR/$1"; }
state_get() { cat "$STATE_DIR/$1" 2>/dev/null || true; }

# render FILE VAR... replaces ${VAR} in FILE with the variable's value (pure bash: no envsubst needed).
render() {
  local f=$1 s v; shift
  s=$(<"$f")
  for v in "$@"; do s=${s//\$\{$v\}/${!v}}; done
  printf '%s\n' "$s"
}
export PATH="$STATE_DIR/bin:$PATH"
