# Common tasks. Recipes that need settings source .env in their own shell, so
# special characters survive. No target deletes data or volumes.

.PHONY: help setup dev run import up stop logs build fmt check require-env

.DEFAULT_GOAL := help

load_env = set -a; . ./.env; set +a
start_minio = docker compose up -d --wait minio

help: ## List the targets
	@awk -F ':.*## ' '/^[a-z-]+:.*## /{printf "  %-7s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

setup: ## Create the database role and database, and write or complete .env
	scripts/setup-db.sh

dev: require-env ## Run on this machine, rebuilding on changes (for development)
	@($(load_env); $(start_minio)) && scripts/dev.sh $(ARGS)

run: require-env ## Run on this machine once, without watching
	@$(load_env); $(start_minio) && go run ./cmd/album $(ARGS)

import: require-env ## Copy old files in data/uploads to object storage
	@$(load_env); $(start_minio) && go run ./cmd/album -import-uploads data/uploads

up: require-env ## Build and start the app in Docker
	@$(load_env); docker compose up --build -d && \
		echo "Album is starting at http://127.0.0.1:$${APP_PORT:-8080}"

stop: require-env ## Stop the Docker app and MinIO
	@$(load_env); docker compose stop

logs: require-env ## Follow the Docker app's logs
	@$(load_env); docker compose logs -f app

build: ## Build the binary to ./album
	go build -o album ./cmd/album

fmt: ## Format the Go code
	gofmt -w .

check: require-env ## Check formatting, vet and test, including database and storage tests
	@files=$$(gofmt -l .) || exit 1; \
	if [ -n "$$files" ]; then printf 'Not gofmt-formatted (run make fmt):\n%s\n' "$$files"; exit 1; fi
	go vet ./...
	@$(load_env); : "$${TEST_DATABASE_URL:?set TEST_DATABASE_URL in .env, see .env.example}"; \
	: "$${TEST_S3_ENDPOINT:?set TEST_S3_ENDPOINT in .env (run make setup)}"; \
	$(start_minio) && go test -race -count=1 ./...

require-env:
	@test -f .env || { echo "No .env file. Run 'make setup' first (see README.md)." >&2; exit 1; }
