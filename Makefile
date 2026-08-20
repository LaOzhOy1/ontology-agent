.PHONY: run run-ontology run-all test build web check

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

build:
	go build ./...
