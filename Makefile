VERSION := $(shell git describe --always --dirty 2>/dev/null || echo dev)
export GOTOOLCHAIN := local

.PHONY: build test web leak
build: web
	@test -f web/dist/index.html && test -f web/dist/admin/admin.html
	go build -ldflags "-X main.version=$(VERSION)" -o bin/ccdr ./cmd/ccdr
test:
	go test ./...
web:
	cd web && npm run build
leak:
	node scripts/leak-check.js
