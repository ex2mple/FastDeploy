.PHONY: build test

build:
	bash scripts/build.sh

test:
	go test ./...
