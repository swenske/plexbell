# plexbell - build, test and package
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//' || echo dev)
GO      ?= go
LDFLAGS := -s -w -X main.version=$(VERSION)
ARCHES  ?= amd64 arm64
NFPM    ?= docker run --rm -u $(shell id -u):$(shell id -g) -v $(CURDIR):/src -w /src -e ARCH -e VERSION -e BINARY goreleaser/nfpm:v2.48.0
GOLANGCI_LINT ?= golangci-lint

.PHONY: build test lint dist deb checksums image clean

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/plexbell ./cmd/plexbell

test:
	$(GO) test -race ./...

lint:
	$(GOLANGCI_LINT) run ./...

# static binaries and tarballs for every architecture
dist:
	@mkdir -p dist
	@for arch in $(ARCHES); do \
	  echo "build linux/$$arch"; \
	  CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/plexbell-linux-$$arch ./cmd/plexbell || exit 1; \
	  tar -czf dist/plexbell_$(VERSION)_linux_$$arch.tar.gz --transform "s,^dist/plexbell-linux-$$arch,plexbell," \
	    dist/plexbell-linux-$$arch config.example.yaml README.md LICENSE || exit 1; \
	done

deb: dist
	@for arch in $(ARCHES); do \
	  ARCH=$$arch VERSION=$(VERSION) BINARY=dist/plexbell-linux-$$arch $(NFPM) package -p deb -f packaging/nfpm.yaml -t dist/ || exit 1; \
	done

checksums:
	cd dist && sha256sum *.deb *.tar.gz > SHA256SUMS

image:
	docker buildx build --build-arg VERSION=$(VERSION) -t plexbell:$(VERSION) --load .

clean:
	rm -rf bin dist
