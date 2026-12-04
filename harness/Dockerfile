# Harness image: Claude Code + Antigravity CLI + tmux + ptyd, the organization standard (rules, permissions,
# first-run settings) and a sample repository. Build context is the repository root.
FROM golang:1.27 AS ptyd
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ptyd cmd/ptyd
COPY internal/ptyd internal/ptyd
RUN CGO_ENABLED=0 go build -trimpath -o /out/ptyd ./cmd/ptyd

FROM debian:trixie-slim
# yes = the person building this image accepts the Antigravity CLI Terms of Service
# (https://antigravity.google/terms); the first-run screen is then skipped. Interaction-data sharing stays off.
ARG AGY_ACCEPT_TERMS=no
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git tmux procps less vim-tiny \
      python3 python3-pytest jq locales-all && rm -rf /var/lib/apt/lists/*
ENV HOME=/root LANG=C.UTF-8 PATH=/root/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
WORKDIR /root
# Official installers (latest release at build time).
RUN curl -fsSL https://claude.ai/install.sh | bash && claude --version
RUN curl -fsSL https://antigravity.google/cli/install.sh | bash && agy --version
COPY harness/seed/root/ /root/
RUN v="$(claude --version | awk '{print $1}')" \
 && jq --arg v "$v" '.lastOnboardingVersion = $v' /root/.claude.json > /tmp/c.json && mv /tmp/c.json /root/.claude.json \
 && if [ "$AGY_ACCEPT_TERMS" != "yes" ]; then rm -f /root/.gemini/antigravity-cli/cache/onboarding.json; fi
# One organization standard for both harnesses: the same rules file, plus each harness's permission deny list.
COPY harness/org-rules.md /etc/claude-code/CLAUDE.md
COPY harness/org-rules.md /root/.gemini/AGENTS.md
COPY harness/managed-settings.json /etc/claude-code/managed-settings.json
COPY harness/workspace/ /workspace/
RUN git config --global user.email agent@example.invalid && git config --global user.name "factory agent" \
 && git config --global init.defaultBranch main \
 && cd /workspace/todo-api && git init -q && git add -A && git commit -qm "initial"
COPY --from=ptyd /out/ptyd /usr/local/bin/ptyd
COPY harness/test-image.sh /usr/local/bin/test-image.sh
ENV PORT=80 WORKDIR=/workspace/todo-api
WORKDIR /workspace/todo-api
ENTRYPOINT ["/usr/local/bin/ptyd"]
