.PHONY: run test lint build fmt vet docker-up docker-down

run:
	go run ./cmd/gateway

test:
	go test ./...

lint: vet
	go vet ./...

vet:
	go vet ./...

fmt:
	gofmt -s -w .

build:
	go build -o bin/gateway ./cmd/gateway

docker-up:
	docker compose up -d

docker-down:
	docker compose down
