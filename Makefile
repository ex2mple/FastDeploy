.PHONY: build release test

build:
	bash scripts/build.sh

release:
	bash scripts/build.sh release

test:
	go test ./...
