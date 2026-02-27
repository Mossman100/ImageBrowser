APP_NAME ?= image-library-indexer
DB_URL ?= postgres://postgres:postgres@localhost:5432/image_indexer?sslmode=disable
GOOSE ?= goose

.PHONY: build run test migrate-up migrate-down migrate-status lint

build:
	go build -o bin/$(APP_NAME) ./cmd/server

run:
	go run ./cmd/server

test:
	go test ./...

migrate-up:
	$(GOOSE) -dir migrations postgres "$(DB_URL)" up

migrate-down:
	$(GOOSE) -dir migrations postgres "$(DB_URL)" down

migrate-status:
	$(GOOSE) -dir migrations postgres "$(DB_URL)" status

lint:
	go fmt ./...
