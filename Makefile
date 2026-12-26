VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.2.0)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X github.com/xixihhhh/muxgate/internal/version.Version=$(VERSION) \
	-X github.com/xixihhhh/muxgate/internal/version.Commit=$(COMMIT) \
	-X github.com/xixihhhh/muxgate/internal/version.BuildDate=$(DATE)

.PHONY: build test vet dev docker clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/muxgate ./cmd/muxgate

test:
	go test -race -v ./...

vet:
	go vet ./...

dev:
	go run ./cmd/muxgate serve --mode dry-run

docker:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg BUILD_DATE=$(DATE) -t muxgate:$(VERSION) .

clean:
	rm -rf bin dist
