all: build

.PHONY: all build test lint verify verify-deps clean go-deps image image-dev release-gh

build:
	hack/build.sh

test:
	hack/go-test.sh

lint:
	hack/go-lint.sh

verify-deps:
	hack/verify-deps.sh

verify: lint test verify-deps

clean:
	rm -rf bin/

go-deps:
	go mod tidy && go mod vendor && go mod verify

image:
	podman build -t localhost/kit-ci:latest .

image-dev: build
	podman build -f Dockerfile.dev -t localhost/kit-ci:latest .

release-gh:
	hack/release-gh.sh
