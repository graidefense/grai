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
PLATFORMS ?= linux/amd64 linux/arm64 darwin/arm64 darwin/amd64 windows/amd64 windows/arm64

dist: test
	rm -rf dist && mkdir dist
	set -e; for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; name=grai-$$(echo $$os | sed s/darwin/macos/)-$$arch; \
		rm -rf dist/grai && mkdir dist/grai; \
		bin=grai; [ $$os = windows ] && bin=grai.exe; \
		GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags="-s -w" -o dist/grai/$$bin .; \
		cp -r README.md LICENSE.md GEIST.md docs example dist/grai/; \
		cp "$$(go env GOROOT)/LICENSE" dist/grai/LICENSE.go; \
		if [ $$os = windows ]; then (cd dist && zip -qr $$name.zip grai); else tar -C dist -czf dist/$$name.tar.gz grai; fi; \
	done
	rm -rf dist/grai
	cd dist && sha256sum grai-* > SHA256SUMS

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
