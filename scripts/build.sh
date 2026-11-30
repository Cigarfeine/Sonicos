#!/usr/bin/env sh
# Local build/test helper.
set -eu
gofmt -w ./cmd ./internal
go vet ./...
go build -o bin/sonicos ./cmd/sonicos
go test ./...