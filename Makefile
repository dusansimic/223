.PHONY: e2e gen lint test build db-up db-down fmt

gen:
	buf generate
	cd backend && go tool sqlc generate

lint:
	buf lint
	cd backend && go tool sqlc vet
	cd backend && go vet ./...
	cd backend && go tool golangci-lint run ./...
	cd frontend && pnpm lint && pnpm typecheck
	@if command -v docker >/dev/null 2>&1; then $(MAKE) prom-check; else echo "docker not found, skipping prom-check"; fi

test:
	cd backend && go test ./...
	cd frontend && pnpm test

build:
	cd frontend && pnpm build
	rm -rf backend/internal/web/dist && cp -r frontend/dist backend/internal/web/dist
	cd backend && go build -o bin/wasched ./cmd/wasched

fmt:
	cd backend && go tool golangci-lint fmt ./...
	cd frontend && pnpm format

db-up:
	docker compose -f docker-compose.dev.yml up -d --wait

db-down:
	docker compose -f docker-compose.dev.yml down

e2e:
	docker compose -f docker-compose.dev.yml up -d --wait
	cd frontend && pnpm exec playwright test

docker-build:
	docker build -f deploy/Dockerfile -t wasched:dev .

PROM_IMAGE := prom/prometheus:v3.16.0
prom-check:
	docker run --rm -v $(CURDIR)/deploy/prometheus:/etc/prometheus:ro --entrypoint promtool $(PROM_IMAGE) check config /etc/prometheus/prometheus.yml
	docker run --rm -v $(CURDIR)/deploy/prometheus:/etc/prometheus:ro --entrypoint promtool $(PROM_IMAGE) check rules /etc/prometheus/alerts.yml
