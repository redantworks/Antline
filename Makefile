.PHONY: run tidy test web-build build docker-up

run:
	go run ./cmd/api

tidy:
	go mod tidy

test:
	go test ./...

# Build frontend ke web/dist (wajib sebelum go build agar ter-embed).
web-build:
	cd web && bun install && bun run build

# Satu binary berisi API + frontend.
build: web-build
	CGO_ENABLED=0 go build -o bin/api ./cmd/api

docker-up:
	docker compose up --build
