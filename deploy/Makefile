.PHONY: help up down build run test lint migrate seed clean logs

APP_NAME   := inter-money
GO_CMD     := go
DOCKER_CMD := docker compose

GREEN  := \033[0;32m
YELLOW := \033[0;33m
RESET  := \033[0m

help:
	@echo ""
	@echo "$(GREEN)Inter-Money - Commandes disponibles$(RESET)"
	@echo ""
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  $(YELLOW)%-20s$(RESET) %s\n", $$1, $$2}'
	@echo ""

up: ## Demarre tous les services (API + PostgreSQL + Redis)
	@echo "$(GREEN)Demarrage de l'environnement Inter-Money...$(RESET)"
	$(DOCKER_CMD) -f deploy/docker-compose.yml up -d
	@echo "$(GREEN)API disponible sur http://localhost:8080$(RESET)"

up-tools: ## Demarre avec Adminer (interface DB)
	$(DOCKER_CMD) -f deploy/docker-compose.yml --profile tools up -d

down: ## Arrete tous les services
	$(DOCKER_CMD) -f deploy/docker-compose.yml down

down-volumes: ## Arrete et supprime les volumes (reset complet)
	$(DOCKER_CMD) -f deploy/docker-compose.yml down -v

logs: ## Affiche les logs en temps reel
	$(DOCKER_CMD) -f deploy/docker-compose.yml logs -f api

logs-db: ## Affiche les logs PostgreSQL
	$(DOCKER_CMD) -f deploy/docker-compose.yml logs -f postgres

restart: ## Redemarre l'API sans toucher a la DB
	$(DOCKER_CMD) -f deploy/docker-compose.yml restart api

build: ## Compile le binaire
	$(GO_CMD) build -o ./bin/$(APP_NAME) ./cmd/api
	@echo "$(GREEN)Binaire compile : ./bin/$(APP_NAME)$(RESET)"

run: ## Lance l'API localement (PostgreSQL et Redis doivent tourner)
	@test -f .env || (echo "$(YELLOW)Fichier .env manquant - copier .env.example$(RESET)" && exit 1)
	$(GO_CMD) run ./cmd/api

run-air: ## Lance avec hot-reload via Air
	air

migrate: ## Applique les migrations SQL
	@echo "$(GREEN)Application des migrations...$(RESET)"
	psql $${DATABASE_URL} -f migrations/001_schema.sql
	psql $${DATABASE_URL} -f migrations/002_airtime.sql
	@echo "$(GREEN)Migrations appliquees$(RESET)"

migrate-docker: ## Migrations via Docker
	$(DOCKER_CMD) -f deploy/docker-compose.yml exec postgres psql -U intermoney -d intermoney -f /docker-entrypoint-initdb.d/01_schema.sql
	$(DOCKER_CMD) -f deploy/docker-compose.yml exec postgres psql -U intermoney -d intermoney -f /docker-entrypoint-initdb.d/02_airtime.sql

seed: ## Insere des donnees de test
	psql $${DATABASE_URL} -f scripts/seed.sql

db-shell: ## Ouvre un shell PostgreSQL
	$(DOCKER_CMD) -f deploy/docker-compose.yml exec -it postgres psql -U intermoney -d intermoney

redis-shell: ## Ouvre un shell Redis
	$(DOCKER_CMD) -f deploy/docker-compose.yml exec -it redis redis-cli

float-status: ## Affiche le statut du float en temps reel
	@curl -s http://localhost:8080/admin/float/status | python3 -m json.tool

test: ## Lance tous les tests
	$(GO_CMD) test ./... -v -count=1

test-short: ## Tests rapides (sans integration)
	$(GO_CMD) test ./... -short -count=1

test-float: ## Tests du FloatMonitor uniquement
	$(GO_CMD) test ./internal/float/... -v -run TestFloat

test-coverage: ## Rapport de couverture
	$(GO_CMD) test ./... -coverprofile=coverage.out
	$(GO_CMD) tool cover -html=coverage.out -o coverage.html
	@echo "$(GREEN)Rapport : coverage.html$(RESET)"

test-race: ## Tests avec detection de race conditions
	$(GO_CMD) test ./... -race -count=1

lint: ## Analyse statique du code
	golangci-lint run ./...

fmt: ## Formatage du code
	$(GO_CMD) fmt ./...
	goimports -w .

vet: ## go vet
	$(GO_CMD) vet ./...

check: fmt vet lint test-short ## Verifications completes avant commit

audit: ## Audit des dependances (vulnerabilites)
	govulncheck ./...

secrets-check: ## Verifie qu'aucun secret n'est dans le code
	@grep -rn "ORANGE_SECRET\|MOOV_API_KEY\|JWT_SECRET" --include="*.go" . \
		| grep -v "_test.go" | grep -v ".env" \
		| grep -v "os.Getenv" || echo "$(GREEN)Aucun secret hardcode detecte$(RESET)"

clean: ## Supprime les artefacts de build
	rm -rf ./bin coverage.out coverage.html

clean-all: down-volumes clean ## Reset complet (Docker + build)
	@echo "$(GREEN)Environnement reinitialise$(RESET)"
