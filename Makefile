.PHONY: all build test lint clean

all: lint test build

build:
	go build -o bin/seedflake ./cmd/seedflake

test:
	go test -race ./...

lint:
	@files=$$(gofmt -l .); \
	if [ -n "$$files" ]; then \
		echo "These files need gofmt:"; echo "$$files"; exit 1; \
	fi
	go vet ./...

clean:
	rm -rf bin