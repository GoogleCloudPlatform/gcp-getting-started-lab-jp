#!/usr/bin/env bash
# Runs inside the built harness image (Cloud Build step). Fails the build if the image would not start cleanly
# in a Substrate actor or if anything secret-looking got baked in.
set -euo pipefail
fail() { echo "FAIL: $*" >&2; exit 1; }
claude --version >/dev/null || fail "claude not runnable"
agy --version >/dev/null || fail "agy not runnable"
cc_ver=$(claude --version | awk '{print $1}')
jq -e --arg v "$cc_ver" '.hasCompletedOnboarding == true and .lastOnboardingVersion == $v and .projects["/workspace/todo-api"].hasTrustDialogAccepted == true' /root/.claude.json >/dev/null \
  || fail "/root/.claude.json does not skip first-run screens for Claude Code $cc_ver"
jq -e '.permissions.deny | index("Bash(curl:*)") and index("Read(./.env)")' /etc/claude-code/managed-settings.json >/dev/null || fail "managed settings"
[ -s /etc/claude-code/CLAUDE.md ] || fail "org CLAUDE.md missing"
cmp -s /etc/claude-code/CLAUDE.md /root/.gemini/AGENTS.md || fail "org rules differ between Claude Code and Antigravity"
jq -e '.modelProvider == "gemini" and (.trustedWorkspaces | index("/workspace/todo-api")) and (.permissions.deny | index("command(curl)"))' \
  /root/.gemini/antigravity-cli/settings.json >/dev/null || fail "antigravity settings"
[ -f /workspace/todo-api/AGENTS.md ] || fail "repo AGENTS.md missing"
[ ! -e /workspace/todo-api/CLAUDE.md ] || fail "repo CLAUDE.md would hide AGENTS.md from Claude Code"
[ -x /usr/local/bin/ptyd ] || fail "ptyd missing"
(cd /workspace/todo-api && python3 -m pytest -q >/dev/null) || fail "sample repo tests fail"
if grep -rIl -e 'ya29\.' -e 'BEGIN PRIVATE KEY' -e 'BEGIN EC PRIVATE KEY' /root /etc /workspace 2>/dev/null | grep -q .; then
  fail "secret-looking content in the image"
fi
if [ -f /root/.gemini/antigravity-cli/cache/onboarding.json ]; then echo "antigravity: enabled (terms accepted at build)"; else echo "antigravity: disabled (AGY_ACCEPT_TERMS!=yes)"; fi
echo "IMAGE OK (claude $cc_ver, agy $(agy --version))"
