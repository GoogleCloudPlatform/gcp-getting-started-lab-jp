#!/usr/bin/env bash
# Live end-to-end test: port-forwards the factory (a free local port unless E2E_PORT is set) and runs the Go
# e2e suite against it.
source "$(dirname "$0")/../../infra/lib.sh"
load_config
forward_factory "${E2E_PORT:-}"
trap 'kill "$FORWARD_PID" 2>/dev/null' EXIT
echo "factory: $FACTORY_URL"
mkdir -p "$REPO_ROOT/docs"
FACTORY_URL="$FACTORY_URL" ATESPACE="$ATESPACE" BUCKET="$BUCKET" \
RESULTS_FILE="${RESULTS_FILE:-$REPO_ROOT/docs/e2e-results.json}" \
  go test -tags e2e -count=1 -v -timeout 40m "$REPO_ROOT/tests/e2e/"
