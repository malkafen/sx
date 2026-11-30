VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
GO ?= go
export CGO_ENABLED = 0

.PHONY: all sx test vet cross it clean

all: sx

sx:
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o bin/sx ./cmd/sx

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

it: sx
	test/integration/run.sh

cross:
	for os in linux darwin; do for arch in amd64 arm64; do \
	  GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -o /dev/null ./cmd/sx || exit 1; \
	done; done

clean:
	rm -rf bin dist
