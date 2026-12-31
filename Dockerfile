# Stage 1: build the frontend (embedded into the binary via go:embed).
FROM oven/bun:1-alpine AS web
WORKDIR /web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ ./
RUN bun run build

# Stage 2: build the Go binary (needs web/dist from stage 1).
FROM golang:1.26-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
RUN CGO_ENABLED=0 go build -o /antline ./cmd/antline

FROM alpine:3.20
WORKDIR /app
COPY --from=build /antline /app/antline
EXPOSE 8080
CMD ["/app/antline", "api"]
