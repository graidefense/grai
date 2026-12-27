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

# The proposal as a PDF. On Debian and Ubuntu:
# sudo apt install pandoc weasyprint fonts-inter fonts-dejavu-core
paper: geist.pdf

geist.pdf: GEIST.md docs/paper.html icon.svg
	@command -v pandoc >/dev/null && command -v weasyprint >/dev/null || \
		{ echo "This needs two programs: sudo apt install pandoc weasyprint fonts-inter fonts-dejavu-core"; exit 1; }
	pandoc GEIST.md --from gfm --to html5 --template docs/paper.html --metadata title=geist --output paper.tmp.html
	weasyprint paper.tmp.html $@
	rm -f paper.tmp.html

clean:
	rm -rf grai dist geist.pdf paper.tmp.html

.PHONY: test install dist paper clean
