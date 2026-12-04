#!/usr/bin/env bash
# Density and burst-resume measurement (creates COUNT sessions, default 100; deletes them afterwards).
# Port-forwards the factory on a free local port unless CAP_PORT is set.
source "$(dirname "$0")/../../infra/lib.sh"
load_config
forward_factory "${CAP_PORT:-}"
trap 'kill "$FORWARD_PID" 2>/dev/null' EXIT
echo "factory: $FACTORY_URL"
mkdir -p "$REPO_ROOT/docs"
FACTORY_URL="$FACTORY_URL" RESULTS_FILE="${RESULTS_FILE:-$REPO_ROOT/docs/capacity-results.json}" \
  go test -tags capacity -count=1 -v -timeout 60m "$REPO_ROOT/tests/capacity/"
