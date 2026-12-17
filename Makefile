GO ?= go
VERSION := $(shell cat VERSION)
LDFLAGS := -s -w -X main.version=$(VERSION)
PLATFORMS := darwin-arm64 darwin-amd64 linux-amd64 linux-arm64
SHA256 := $(shell command -v sha256sum >/dev/null 2>&1 && echo sha256sum || echo "shasum -a 256")

HOST := $(shell $(GO) env GOHOSTOS)-$(shell $(GO) env GOHOSTARCH)
SOURCES := $(wildcard *.go) go.mod go.sum VERSION Makefile

.DEFAULT_GOAL := dist

test:
	$(GO) test ./...
	$(GO) vet ./...

fmt:
	gofmt -l -w .

# Release binaries for every platform and their checksums, as uploaded by
# `make release`. Only binaries older than the sources are rebuilt.
dist: $(PLATFORMS:%=dist/aitools-%)
	cd dist && $(SHA256) $(PLATFORMS:%=aitools-%) > checksums.txt

# Install the dist/ binary for this system to ~/bin or ~/.local/bin. Without a
# terminal on stdin, setup does not offer to delete this checkout.
install: dist
	dist/aitools-$(HOST) setup </dev/null

dist/aitools-%: $(SOURCES)
	CGO_ENABLED=0 GOOS=$(word 1,$(subst -, ,$*)) GOARCH=$(word 2,$(subst -, ,$*)) \
		$(GO) build -ldflags "$(LDFLAGS)" -o $@ .

# Tag v$(VERSION) on the pushed HEAD and publish the GitHub release that
# install.sh downloads from.
release: test
	rm -rf dist
	$(MAKE) dist
	gh release create v$(VERSION) dist/aitools-* dist/checksums.txt \
		--title "aitools $(VERSION)" --generate-notes --target $$(git rev-parse HEAD)

clean:
	rm -rf dist

.PHONY: dist install test fmt release clean
