.PHONY: build test check fixtures

build:
	go build -trimpath -o gh-mdzip .

test:
	go test -race ./...

check:
	go vet ./...
	go test -race ./...
	@test -z "$$(gofmt -l .)"

fixtures:
	go generate ./internal/fixtures
