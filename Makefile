.PHONY: build run test docker-up docker-down

build:
	go build -o bin/deploy-service ./cmd/api

run:
	@set -a; if [ -f .env ]; then . ./.env; fi; set +a; CONFIG_PATH=$${CONFIG_PATH:-config/config.yaml} go run ./cmd/api

test:
	go vet ./...
	go test -race ./...

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down
