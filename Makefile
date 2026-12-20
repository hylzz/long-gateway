.PHONY: run test lint build fmt vet db-init migrate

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

migrate:
	go run ./cmd/admin -action migrate

db-init:
	bash scripts/postgres/init.sh
