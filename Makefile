.PHONY: run test lint build fmt vet db-init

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

db-init:
	bash scripts/postgres/init.sh
