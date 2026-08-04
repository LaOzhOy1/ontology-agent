.PHONY: run test build mcpdemo web check

run:
	go run ./cmd/api

mcpdemo:
	go run ./cmd/mcpdemo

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
