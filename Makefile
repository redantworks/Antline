.PHONY: run tidy test web-build build docker-up

run:
	go run ./cmd/antline api

tidy:
	go mod tidy

test:
	@test -n "$$TEST_DATABASE_URL" || echo "WARNING: TEST_DATABASE_URL is not set, database tests are SKIPPED (docker compose up db)"
	go test ./...

# Build the frontend into web/dist (required before go build so it gets embedded).
web-build:
	cd web && bun install && bun run build

# One binary holding the API and the frontend.
build: web-build
	CGO_ENABLED=0 go build -o bin/antline ./cmd/antline

docker-up:
	docker compose up --build
