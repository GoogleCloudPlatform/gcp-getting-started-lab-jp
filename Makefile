# Software Factory on GKE — run `make help`.
SHELL := /usr/bin/env bash
.DEFAULT_GOAL := help

help: ## Show targets
	@grep -E '^[a-z0-9-]+:.*?## ' $(MAKEFILE_LIST) | awk -F':.*?## ' '{printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'
preflight: ## Check tools, config.env and the project
	@infra/preflight.sh
gcp: ## APIs, snapshot bucket, Artifact Registry, service accounts, IAM
	@infra/10-gcp.sh
cluster: ## GKE Standard cluster (own kubeconfig in .kube/)
	@infra/20-cluster.sh
substrate: ## Install Agent Substrate v1.0.0
	@infra/30-substrate.sh
images: ## Build harness, factory and model-gateway images with Cloud Build
	@infra/40-images.sh
deploy: ## Deploy services, worker pool, actor templates and policies
	@infra/50-deploy.sh
up: preflight gcp cluster substrate images deploy ## Everything above, in order
ui: ## Open the console on http://localhost:8080, or a free port if 8080 is taken (port-forward)
	@infra/ui.sh
web: ## Build the web UI into internal/factory/static (local go run)
	@cd web && npm ci && npm run build && rm -rf ../internal/factory/static && cp -r dist ../internal/factory/static
e2e: ## Live end-to-end test against the deployed stack
	@tests/e2e/e2e.sh
capacity: ## Density / burst-resume measurement (creates 100 sessions)
	@tests/capacity/capacity.sh
floor: ## Press 「まとめて依頼」 and measure ten agents working at once
	@tests/floor/floor.sh
test: ## Offline tests (Go, web)
	@go test -race ./... && cd web && npx vitest run
down: ## Delete everything `make up` created (asks first; YES=1 skips)
	@infra/90-teardown.sh
.PHONY: help preflight gcp cluster substrate images deploy up ui web e2e capacity floor test down
