-include .env
export

MIGRATIONS_DIR := migrations
IMAGE ?= trip-service:local
VERSION ?= dev
LDFLAGS := -X github.com/maksimkasimovhse/TripGo/internal/infra/telemetry.Version=$(VERSION)
DOCKER_NETWORK ?= kind
DOCKER_HTTP_PORT ?= 8080
DOCKER_GRPC_PORT ?= 9091
DOCKER_BROKER_BROKERS ?= tripgo-local-control-plane:30402
DOCKER_BROKER_ADVERTISED_ADDR ?= localhost:24092
DOCKER_DATABASE_URL ?= postgres://tripgo:tripgo@tripgo-local-control-plane:30403/tripgo?sslmode=disable
DOCKER_OTLP_ENDPOINT ?= http://tripgo-local-control-plane:30406
DOCKER_PUSH_GRPC_ADDR ?= tripgo-local-control-plane:30409
PROTOC ?= protoc
PROTOC_INCLUDE ?= $(wildcard $(HOME)/.local/include)
PROTO_TOOLS := $(CURDIR)/bin/tools
GOLANGCI_LINT_VERSION := v2.15.0
GOLANGCI_LINT := $(CURDIR)/bin/tools/golangci-lint/$(GOLANGCI_LINT_VERSION)/golangci-lint

.PHONY: generate generate-proto migrate migrate-down migrate-status run test test-integration docker-build docker-run generate-mocks lint fmt

generate: generate-mocks generate-proto
	go tool oapi-codegen \
		-generate types,chi-server \
		-package api \
		-include-operation-ids createTrip,getTrip,finishTrip,health,ready,createTripPosition,listTripPositions \
		-o internal/generated/api.gen.go \
		contracts/openapi/trip-service.openapi.yaml

generate-proto:
	GOBIN="$(PROTO_TOOLS)" go install google.golang.org/protobuf/cmd/protoc-gen-go google.golang.org/grpc/cmd/protoc-gen-go-grpc
	$(PROTOC) -I contracts/proto $(if $(PROTOC_INCLUDE),-I "$(PROTOC_INCLUDE)") \
		--plugin=protoc-gen-go="$(PROTO_TOOLS)/protoc-gen-go" \
		--plugin=protoc-gen-go-grpc="$(PROTO_TOOLS)/protoc-gen-go-grpc" \
		--go_out=internal/generated --go_opt=paths=source_relative \
		--go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
		contracts/proto/trip/v1/trip_service.proto contracts/proto/push/v1/push.proto

migrate:
	go tool goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" up

migrate-down:
	go tool goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" down

migrate-status:
	go tool goose -dir $(MIGRATIONS_DIR) postgres "$(DATABASE_URL)" status

run:
	go run -ldflags="$(LDFLAGS)" ./cmd/service

test:
	mkdir -p bin
	go test -race -coverprofile=bin/coverage.out ./...
	go tool cover -func=bin/coverage.out

$(GOLANGCI_LINT):
	GOBIN=$(dir $(GOLANGCI_LINT)) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

lint: $(GOLANGCI_LINT)
	$(GOLANGCI_LINT) run

fmt: $(GOLANGCI_LINT)
	$(GOLANGCI_LINT) fmt

test-integration:
	go test -race -tags=integration -count=1 ./...

docker-build:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

docker-run:
	docker run --rm -p $(DOCKER_HTTP_PORT):8080 -p $(DOCKER_GRPC_PORT):9091 --network $(DOCKER_NETWORK) \
	  -e DATABASE_URL='$(DOCKER_DATABASE_URL)' \
	  -e PUSH_GRPC_ADDR='$(DOCKER_PUSH_GRPC_ADDR)' \
	  -e BROKER_BROKERS='$(DOCKER_BROKER_BROKERS)' \
	  -e BROKER_ADVERTISED_ADDR='$(DOCKER_BROKER_ADVERTISED_ADDR)' \
	  -e TRIP_EVENTS_TOPIC='$(or $(TRIP_EVENTS_TOPIC),trip.events.v1)' \
	  -e TRIP_COMMANDS_TOPIC='$(or $(TRIP_COMMANDS_TOPIC),trip.commands.v1)' \
	  -e TRIP_COMMANDS_DLQ_TOPIC='$(or $(TRIP_COMMANDS_DLQ_TOPIC),trip.commands.v1.dlq)' \
	  -e CONSUMER_GROUP='$(or $(CONSUMER_GROUP),trip-service)' \
	  -e POSITION_WORKERS='$(or $(POSITION_WORKERS),4)' \
	  -e POSITION_QUEUE_SIZE='$(or $(POSITION_QUEUE_SIZE),100)' \
	  -e POSITION_STALE_AFTER='$(or $(POSITION_STALE_AFTER),60s)' \
	  -e POSITION_CHECK_INTERVAL='$(or $(POSITION_CHECK_INTERVAL),30s)' \
	  -e PUSH_REQUEST_TIMEOUT='$(or $(PUSH_REQUEST_TIMEOUT),1s)' \
	  -e POSITION_SCAN_BATCH_SIZE='$(or $(POSITION_SCAN_BATCH_SIZE),100)' \
	  -e POSITION_PRIORITY_QUEUE='$(or $(POSITION_PRIORITY_QUEUE),false)' \
	  -e LOG_LEVEL='$(LOG_LEVEL)' \
	  -e OTEL_EXPORTER_OTLP_ENDPOINT='$(DOCKER_OTLP_ENDPOINT)' \
	  -e OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf \
	  -e OTEL_EXPORTER_OTLP_TIMEOUT='$(or $(OTEL_EXPORTER_OTLP_TIMEOUT),2000)' \
	  -e OTEL_BSP_SCHEDULE_DELAY='$(or $(OTEL_BSP_SCHEDULE_DELAY),1000)' \
	  -e OTEL_BSP_EXPORT_TIMEOUT='$(or $(OTEL_BSP_EXPORT_TIMEOUT),2000)' \
	  -e OTEL_METRIC_EXPORT_INTERVAL='$(or $(OTEL_METRIC_EXPORT_INTERVAL),10000)' \
	  -e OTEL_METRIC_EXPORT_TIMEOUT='$(or $(OTEL_METRIC_EXPORT_TIMEOUT),2000)' \
	  -e OTEL_TRACES_SAMPLER='$(or $(OTEL_TRACES_SAMPLER),parentbased_always_on)' \
	  -e OTEL_TRACES_SAMPLER_ARG='$(OTEL_TRACES_SAMPLER_ARG)' \
	  $(IMAGE)

generate-mocks:
	go generate ./internal/...
