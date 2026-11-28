.PHONY: build test check

build:
	go build -o assistant-telegram-bot ./cmd/assistant-telegram-bot

test:
	go test -race ./...

check:
	go test -race ./...
	go vet ./...
