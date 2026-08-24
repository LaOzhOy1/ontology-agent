.PHONY: run run-ontology run-all test test-integration build web check generate-fundary-proto migrate-up migrate-status runtime-cleanup-dry-run runtime-cleanup agent-tenancy-dry-run agent-tenancy-apply reconcile-tenancy user-cleanup-dry-run user-cleanup

run:
	export http_proxy=http://127.0.0.1:7892; \
	export https_proxy=http://127.0.0.1:7892; \
	go run ./cmd/api

run-ontology:
	go run ./cmd/ontology

run-all:
	@trap 'kill 0' EXIT; \
	export http_proxy=http://127.0.0.1:7892; \
	export https_proxy=http://127.0.0.1:7892; \
	go run ./cmd/ontology & \
	sleep 2 && go run ./cmd/api & \
	sleep 2 && cd web && python3 -m http.server 5173

web:
	cd web && python3 -m http.server 5173

test:
	go test ./...
	@for file in web/*.js; do node --check "$$file"; done
	node --test web/*.test.mjs

check: test
	go vet ./...

generate-fundary-proto:
	cd api/proto/alitasense/fundary/v1 && protoc -I . \
		--go_out=../../../../../internal/fundary/pb \
		--go_opt=paths=source_relative \
		--go_opt='Mfundary.proto=ontofly/internal/fundary/pb;pipelinev1' \
		--go-grpc_out=../../../../../internal/fundary/pb \
		--go-grpc_opt=paths=source_relative \
		--go-grpc_opt='Mfundary.proto=ontofly/internal/fundary/pb;pipelinev1' \
		fundary.proto

test-integration:
	@if [ -z "$$ONTOAGENT_MYSQL_DSN" ] && [ -z "$$ONTOAGENT_POSTGRES_DSN" ]; then \
		echo "ONTOAGENT_MYSQL_DSN or ONTOAGENT_POSTGRES_DSN is required"; \
		exit 1; \
	fi
	go test -tags=integration ./internal/migration ./internal/agentdsl/repo ./internal/agentrun/repo ./internal/chat/repo ./internal/builder/repo ./internal/session/repo ./internal/chatvar/repo ./internal/observability/repo ./internal/runtimecleanup ./internal/admin/repo

migrate-up:
	go run ./cmd/migrate -command up -database all

migrate-status:
	go run ./cmd/migrate -command status -database all

runtime-cleanup-dry-run:
	go run ./cmd/cleanup-runtime -dry-run=true

runtime-cleanup:
	go run ./cmd/cleanup-runtime -dry-run=false

reconcile-tenancy:
	go run ./cmd/reconcile-tenancy

user-cleanup-dry-run:
	@test -n "$(ORGANIZATION)" -a -n "$(USER)" || (echo "ORGANIZATION and USER are required"; exit 1)
	go run ./cmd/delete-user-data -organization "$(ORGANIZATION)" -user "$(USER)"

user-cleanup:
	@test -n "$(ORGANIZATION)" -a -n "$(USER)" || (echo "ORGANIZATION and USER are required"; exit 1)
	go run ./cmd/delete-user-data -organization "$(ORGANIZATION)" -user "$(USER)" -apply

agent-tenancy-dry-run:
	go run ./cmd/migrate-agent-tenancy

agent-tenancy-apply:
	go run ./cmd/migrate-agent-tenancy -apply

build:
	go build ./...
