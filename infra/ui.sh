#!/usr/bin/env bash
# Opens the console through a port-forward (the factory has no public endpoint). Uses port 8080, or a free
# port when 8080 is taken.
source "$(dirname "$0")/lib.sh"
load_config
port=8080
port_free "$port" || port="$(free_port)"
echo "Console: http://localhost:${port}  (Ctrl+C to stop)"
exec kubectl -n "$SYSTEM_NS" port-forward svc/factory "${port}:8080"
