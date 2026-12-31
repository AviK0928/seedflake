.PHONY: all build test lint dist clean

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

# Programs for a release. Commit and tag first: the version comes from the tag.
dist: clean
	@for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do \
		os=$${target%/*}; arch=$${target#*/}; \
		echo "building $$os $$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch \
			go build -trimpath -o dist/seedflake ./cmd/seedflake || exit 1; \
		COPYFILE_DISABLE=1 tar -czf dist/seedflake_$${os}_$$arch.tar.gz \
			-C dist seedflake -C .. LICENSE || exit 1; \
		rm dist/seedflake; \
	done
	cd dist && shasum -a 256 *.tar.gz > checksums.txt

clean:
	rm -rf bin dist