.PHONY: generate migrate migrate-down migrate-reset run tools docker-build docker-run lint test test-integration mutate

ifneq (,$(wildcard .env))
    include .env
    export
endif

docker-build:
	docker build -t trip-service:local .

docker-run:
	docker run --rm -it --network host --env-file .env trip-service:local

lint:
	golangci-lint run

tools:
	go get -tool github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen
	go get -tool github.com/pressly/goose/v3/cmd/goose
	go get -tool go.uber.org/mock/mockgen
	go get -tool google.golang.org/protobuf/cmd/protoc-gen-go
	go get -tool google.golang.org/grpc/cmd/protoc-gen-go-grpc

test:
	go test -race -coverprofile=coverage.out -covermode=atomic ./...
	go tool cover -func=coverage.out | tail -n 1

test-integration:
	@if [ -z "$$DATABASE_URL" ]; then \
		echo "ERROR: DATABASE_URL is required for test-integration"; \
		echo "  source .env or run 'tripgoctl connect' first"; \
		exit 1; \
	fi
	go test -race -tags=integration -cover ./...

generate:
	go tool oapi-codegen -config config/oapi-codegen.yaml contracts/openapi/trip-service.openapi.yaml
	mkdir -p bin internal/generated
	go build -o bin/protoc-gen-go google.golang.org/protobuf/cmd/protoc-gen-go
	go build -o bin/protoc-gen-go-grpc google.golang.org/grpc/cmd/protoc-gen-go-grpc
	protoc \
		--plugin=protoc-gen-go="$(CURDIR)/bin/protoc-gen-go" \
		--plugin=protoc-gen-go-grpc="$(CURDIR)/bin/protoc-gen-go-grpc" \
		--go_out=internal/generated --go_opt=paths=source_relative \
		--go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
		-I contracts/proto \
		contracts/proto/trip/v1/trip_service.proto
	protoc \
		--plugin=protoc-gen-go="$(CURDIR)/bin/protoc-gen-go" \
		--plugin=protoc-gen-go-grpc="$(CURDIR)/bin/protoc-gen-go-grpc" \
		--go_out=internal/generated \
		--go_opt=paths=source_relative \
		--go_opt="Mpush/v1/push.proto=github.com/Kate-Mars/go_labs/internal/generated/push/v1;pushv1" \
		--go-grpc_out=internal/generated \
		--go-grpc_opt=paths=source_relative \
		--go-grpc_opt="Mpush/v1/push.proto=github.com/Kate-Mars/go_labs/internal/generated/push/v1;pushv1" \
		-I contracts/proto \
		contracts/proto/push/v1/push.proto
	go generate ./...

migrate:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" up

migrate-down:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" down

migrate-reset:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" down-to 0

mutate:
	@set -e; for package in \
		internal/domain/trip \
		internal/usecase/trip/create \
		internal/usecase/trip/get \
		internal/usecase/trip/finish \
		internal/http/trip/create \
		internal/http/trip/get \
		internal/http/trip/finish \
		internal/http/domainerror; do \
		echo "=== $$package ==="; \
		gremlins unleash --config .gremlins.yaml "./$$package"; \
	done

run:
	go run ./cmd/trip-service
