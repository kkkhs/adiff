# buf and protoc-gen-go run version-pinned via `go run`; nothing on PATH is trusted.
BUF := go run github.com/bufbuild/buf/cmd/buf@v1.72.0

.PHONY: build test lint fmt generate

build:
	go build -o adiff ./cmd/adiff

test:
	go test -race ./...

lint:
	golangci-lint run ./...

fmt:
	gofmt -w .

generate:
	$(BUF) generate
