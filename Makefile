VERSION := $(shell sed -n 's/^var version = "\(.*\)"/\1/p' main.go)
PREFIX ?= $(HOME)/.local
export CGO_ENABLED = 0
export GOFLAGS += -buildvcs=false

grai: $(wildcard *.go geist/*.go) ui.html icon.svg go.mod
	go build -trimpath -ldflags="-s -w" -o $@ .

test:
	go vet ./...
	go test ./...

install: grai
	install -D -m 755 grai $(PREFIX)/bin/grai

# Release archives. Go's own licence goes in, because its library is in the binary.
dist: test
	rm -rf dist
	for a in amd64 arm64; do \
		d=dist/grai-$(VERSION)-linux-$$a; mkdir -p $$d; \
		GOARCH=$$a go build -trimpath -ldflags="-s -w" -o $$d/grai . || exit 1; \
		cp -r README.md LICENSE GEIST.md docs example $$d/; \
		cp "$$(go env GOROOT)/LICENSE" $$d/LICENSE.go; \
		tar -C dist -czf $$d.tar.gz $$(basename $$d) && rm -r $$d; \
	done
	cd dist && sha256sum *.tar.gz > SHA256SUMS

clean:
	rm -rf grai dist

.PHONY: test install dist clean
