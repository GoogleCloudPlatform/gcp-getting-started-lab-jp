#!/usr/bin/env bash
# Floor run: presses 「まとめて依頼」 and measures ten agents working at once (port-forwards the factory on a free port).
source "$(dirname "$0")/../../infra/lib.sh"
load_config
forward_factory "${FLOOR_PORT:-}"
trap 'kill "$FORWARD_PID" 2>/dev/null' EXIT
echo "factory: $FACTORY_URL"
mkdir -p "$REPO_ROOT/docs"
FACTORY_URL="$FACTORY_URL" RESULTS_FILE="${RESULTS_FILE:-$REPO_ROOT/docs/floor-results.json}" \
  go test -tags floor -count=1 -v -timeout 40m "$REPO_ROOT/tests/floor/"
