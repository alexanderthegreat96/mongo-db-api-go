# Makefile for mongo-db-api-go (REST API for MongoDB)

GO              ?= go
BIN_DIR         ?= bin
API_BIN         ?= $(BIN_DIR)/mongo-api$(shell $(GO) env GOEXE)
COMPOSE_PROJECT ?= mongo-db-api-go
API_SERVICE     ?= mongo-api-container
MONGO_SERVICE   ?= mongo-db-api-container
DOCKER_COMMAND  ?= /bin/sh
# From the git tag. Without one the binary keeps the version set in main.go.
VERSION         ?= $(shell git describe --tags --dirty 2>/dev/null)
LDFLAGS         := -s -w $(if $(VERSION),-X main.version=$(VERSION))

export COMPOSE_PROJECT_NAME := $(COMPOSE_PROJECT)

.PHONY: help build build-all run api-key \
        tidy fmt vet test test-race test-cover check clean \
        docker-build up down restart docker-scope docker-clean docker-purge \
        logs logs-api logs-mongo ps console

help:
	@echo "mongo-db-api-go - Available Commands"
	@echo "===================================="
	@echo "  make build           - Build the API binary into $(BIN_DIR)/"
	@echo "  make build-all       - Build for every platform (build.sh)"
	@echo "  make run             - Run the API from source (needs MongoDB and a .env)"
	@echo ""
	@echo "API keys (for the Docker stack; append LOCAL=1 for make run):"
	@echo "  make api-key add NAME=my-bot     - Create a key and print it"
	@echo "  make api-key remove NAME=my-bot  - Delete a key"
	@echo "  make api-key list                - Show every key"
	@echo ""
	@echo "  make fmt             - gofmt every package"
	@echo "  make vet             - go vet every package"
	@echo "  make test            - Run the test suite"
	@echo "  make test-race       - Run tests with the race detector (needs a C compiler)"
	@echo "  make test-cover      - Run tests and write coverage.html"
	@echo "  make check           - fmt + vet + test"
	@echo "  make tidy            - go mod tidy"
	@echo "  make clean           - Remove build output"
	@echo ""
	@echo "Docker:"
	@echo "  make docker-build    - Build the API image"
	@echo "  make up              - Start the stack in the background"
	@echo "  make down            - Stop and remove containers (keeps images/volumes)"
	@echo "  make restart         - Restart the stack"
	@echo "  make docker-scope    - List what belongs to this project (safe, read-only)"
	@echo "  make docker-clean    - down + remove images this project built"
	@echo "  make docker-purge CONFIRM=yes - docker-clean + DELETE all MongoDB data (keeps API keys)"
	@echo "  make logs            - Follow all service logs"
	@echo "  make logs-api        - Follow the API logs"
	@echo "  make logs-mongo      - Follow the MongoDB logs"
	@echo "  make ps              - Show container status"
	@echo "  make console         - Shell into the API container"

## -------- local (no containers) --------

build:
	@mkdir -p $(BIN_DIR)
	$(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(API_BIN) .
	@echo "Built $(API_BIN)"

build-all:
	bash build.sh

run:
	$(GO) run .

# make api-key add NAME=my-bot | make api-key remove NAME=my-bot | make api-key list
# Works on the Docker stack's keys, or on ./data (used by make run) with LOCAL=1.
ifeq ($(firstword $(MAKECMDGOALS)),api-key)
API_KEY_ACTION := $(wordlist 2,$(words $(MAKECMDGOALS)),$(MAKECMDGOALS))
# Only from the command line: some systems set NAME in the environment.
API_KEY_NAME   := $(if $(filter command,$(firstword $(origin NAME))),$(NAME))
ifeq ($(filter add remove list,$(API_KEY_ACTION)),)
$(error usage: make api-key add NAME=my-bot | make api-key remove NAME=my-bot | make api-key list)
endif
ifneq ($(words $(API_KEY_ACTION)),1)
$(error give one action and pass the name as NAME=my-bot)
endif
ifneq ($(API_KEY_ACTION),list)
ifeq ($(strip $(API_KEY_NAME)),)
$(error which key? make api-key $(API_KEY_ACTION) NAME=my-bot)
endif
endif
# The action is an argument, not a target of its own.
.PHONY: $(API_KEY_ACTION)
$(API_KEY_ACTION):
	@:
endif

# "run --rm" instead of "exec", so it also works while the stack is down.
api-key:
	@$(if $(LOCAL),$(GO) run .,docker compose run --rm --no-deps $(API_SERVICE)) \
		keys $(API_KEY_ACTION) $(if $(filter add remove,$(API_KEY_ACTION)),"$(API_KEY_NAME)")

tidy:
	$(GO) mod tidy

fmt:
	$(GO) fmt ./...

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

test-race:
	CGO_ENABLED=1 $(GO) test -race ./...

test-cover:
	$(GO) test -coverprofile=coverage.out ./...
	$(GO) tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report written to coverage.html"

check: fmt vet test

clean:
	@rm -rf $(BIN_DIR) coverage.out coverage.html
	@echo "Build output removed"

## -------- docker --------

docker-build:
	docker compose build

up:
	docker compose up -d

down:
	docker compose down

restart:
	docker compose restart

# Read-only: shows exactly what this compose project owns before any teardown.
docker-scope:
	@echo "== containers =="
	@docker ps -a --filter label=com.docker.compose.project=$(COMPOSE_PROJECT) \
		--format 'table {{.Names}}\t{{.Image}}\t{{.Status}}'
	@echo ""
	@echo "== images =="
	@docker compose images
	@echo ""
	@echo "== volumes =="
	@docker volume ls --filter label=com.docker.compose.project=$(COMPOSE_PROJECT)

# As down, plus the image this project built. The image has a fixed name, which
# "down --rmi local" would skip.
docker-clean:
	docker compose down --remove-orphans
	-docker image rm mongodb-api

# As docker-clean, plus the mongo-db-data volume. This DELETES every database.
# The volume is named instead of using "down --volumes", which would delete the
# API keys too.
docker-purge:
	@if [ "$(CONFIRM)" != "yes" ]; then \
		echo "This deletes every database in the Docker stack. Run: make docker-purge CONFIRM=yes"; \
		exit 1; \
	fi
	@$(MAKE) --no-print-directory docker-clean
	-docker volume rm $(COMPOSE_PROJECT)_mongo-db-data

logs:
	docker compose logs -f --tail=100

logs-api:
	docker compose logs -f --tail=100 $(API_SERVICE)

logs-mongo:
	docker compose logs -f --tail=100 $(MONGO_SERVICE)

ps:
	docker compose ps

console:
	docker compose exec $(API_SERVICE) $(DOCKER_COMMAND)

.DEFAULT_GOAL := help
